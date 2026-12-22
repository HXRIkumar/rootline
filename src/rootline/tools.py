"""Connects an investigation to the Go tool server: MCP for the agents, gRPC for checking citations."""

from collections.abc import AsyncIterator, Sequence
from contextlib import asynccontextmanager
from typing import NamedTuple, Protocol

import grpc
from mcp import ClientSession
from mcp.client.streamable_http import streamable_http_client

from rootline.v1 import evidence_pb2 as pb
from rootline.v1 import evidence_pb2_grpc as rpc


class Fact(NamedTuple):
    text: str
    claim: bool = False  # an application wrote it, so it proves nothing about the cluster by itself


class Evidence(Protocol):
    """What an investigation needs from the outside world."""

    specs: list[dict]  # tool definitions in the form the model expects

    async def call(self, name: str, arguments: dict) -> str: ...
    async def lookup(self, ids: Sequence[str]) -> dict[str, Fact]: ...


class ToolServer:
    def __init__(self, session: ClientSession, stub: rpc.EvidenceServiceStub, incident: str):
        self._session, self._stub, self._incident = session, stub, incident
        self.specs: list[dict] = []
        self.calls: list[tuple[str, dict]] = []

    async def load(self) -> None:
        for tool in (await self._session.list_tools()).tools:
            self.specs.append(
                {
                    "type": "function",
                    "name": tool.name,
                    "description": tool.description,
                    "parameters": tool.input_schema,
                    "strict": False,
                }
            )

    async def call(self, name: str, arguments: dict) -> str:
        """Runs a tool. A mistake by the model comes back as text it can learn from."""
        self.calls.append((name, arguments))
        if name not in {s["name"] for s in self.specs}:
            return f"There is no tool called {name}."
        result = await self._session.call_tool(name, arguments)
        text = "\n".join(c.text for c in result.content if c.type == "text")
        return f"The tool failed: {text}" if result.is_error else text

    async def lookup(self, ids: Sequence[str]) -> dict[str, Fact]:
        """Each real piece of evidence by ID. Invented IDs are simply absent."""
        if not ids:
            return {}
        found = await self._stub.GetEvidence(
            pb.GetEvidenceRequest(incident=self._incident, ids=list(ids))
        )
        return {i.id: Fact(i.text, i.claim) for i in found.items}


@asynccontextmanager
async def connect(
    incident: str, mcp: str = "http://127.0.0.1:7071", grpc_address: str = "127.0.0.1:7070"
) -> AsyncIterator[ToolServer]:
    async with (
        grpc.aio.insecure_channel(grpc_address) as channel,
        streamable_http_client(f"{mcp}/mcp/{incident}") as streams,
        ClientSession(streams[0], streams[1]) as session,
    ):
        await session.initialize()
        server = ToolServer(session, rpc.EvidenceServiceStub(channel), incident)
        await server.load()
        yield server
