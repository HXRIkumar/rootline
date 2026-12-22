"""The only place that calls a language model, so the spending limit can't be bypassed."""

import asyncio
import fcntl
import json
import os
import random
import time
import uuid
from dataclasses import dataclass, field
from datetime import UTC, datetime
from pathlib import Path
from typing import Any, Protocol

from dotenv import dotenv_values
from openai import AsyncOpenAI, RateLimitError
from openai.lib._pydantic import to_strict_json_schema
from pydantic import BaseModel, ValidationError

MODEL = "gpt-6-luna"
# USD per million tokens, checked 22 Dec 2026.
PRICE = {"fresh": 0.10, "cached": 0.01, "written": 0.125, "output": 0.50}
MAX_WAITS = 30  # rate limits to sit out before giving up, about ten minutes in all
HARD_LIMIT_USD = 3.00  # Hari's limit for the project so far. Raising it needs his approval.


class BudgetExceeded(RuntimeError):
    """The next call could pass the spending limit, so it was not sent."""


class ModelError(RuntimeError):
    """The model returned nothing usable."""


class Ledger:
    """Every dollar spent, in an append-only file shared by all processes.

    A call first reserves the most it could cost, then replaces that with the real cost. Parallel
    calls therefore can't pass the limit together. A crash leaves the reservation, which errs on the
    safe side.
    """

    def __init__(self, path: Path, limit: float = HARD_LIMIT_USD) -> None:
        self.path, self.limit = path, min(limit, HARD_LIMIT_USD)

    def spent(self) -> float:
        return self._total(self.path.read_text()) if self.path.exists() else 0.0

    @staticmethod
    def _total(text: str) -> float:
        latest = {}
        for line in text.splitlines():
            row = json.loads(line)
            latest[row["id"]] = row["usd"]
        return sum(latest.values())

    def _append(self, usd: float, call: str, reserve: bool, **info: Any) -> None:
        self.path.parent.mkdir(parents=True, exist_ok=True)
        with self.path.open("a+") as f:
            fcntl.flock(f, fcntl.LOCK_EX)
            if reserve:
                f.seek(0)
                spent = self._total(f.read())
                if spent + usd > self.limit:
                    raise BudgetExceeded(f"${spent:.4f} of ${self.limit:.2f} is used or reserved")
            now = datetime.now(UTC).isoformat(timespec="seconds")
            f.write(json.dumps({"id": call, "ts": now, "usd": round(usd, 7), **info}) + "\n")

    def reserve(self, usd: float) -> str:
        call = uuid.uuid4().hex[:12]
        self._append(usd, call, reserve=True)
        return call

    def settle(self, call: str, usd: float, **info: Any) -> None:
        self._append(usd, call, reserve=False, **info)


@dataclass
class Usage:
    """Tokens, money and calls for one investigation."""

    calls: int = 0
    input_tokens: int = 0
    cached_tokens: int = 0
    output_tokens: int = 0
    usd: float = 0.0
    waited: float = 0.0  # seconds spent waiting for the provider's rate limit


@dataclass
class Reply:
    parsed: Any = None
    tool_calls: list[tuple[str, str, dict]] = field(
        default_factory=list
    )  # call id, name, arguments
    items: list[dict] = field(default_factory=list)  # to append to the next request


class Model(Protocol):
    usage: Usage
    effort: str  # how hard to think: "low", "medium" or "high"

    async def ask(
        self,
        system: str,
        messages: list[dict],
        schema: type[BaseModel],
        tools: list[dict] | None = None,
    ) -> Reply: ...


def price(fresh: int, cached: int, written: int, output: int) -> float:
    return (
        fresh * PRICE["fresh"]
        + cached * PRICE["cached"]
        + written * PRICE["written"]
        + output * PRICE["output"]
    ) / 1e6


class Luna:
    """GPT-6 Luna. Use one instance per investigation, so ``usage`` is that investigation's cost."""

    def __init__(
        self,
        ledger: Ledger,
        client: Any = None,
        effort: str = "low",
        max_output: int = 4000,
        label: str = "",
    ) -> None:
        self.ledger, self.effort, self.max_output, self.label = ledger, effort, max_output, label
        self.usage = Usage()
        self._client = client or _openai()

    async def ask(
        self,
        system: str,
        messages: list[dict],
        schema: type[BaseModel],
        tools: list[dict] | None = None,
    ) -> Reply:
        payload: dict[str, Any] = {
            "model": MODEL,
            "input": [{"role": "developer", "content": system}, *messages],
            "reasoning": {"effort": self.effort},
            "include": ["reasoning.encrypted_content"],
            "max_output_tokens": self.max_output,
            "store": False,
            "text": {
                "format": {
                    "type": "json_schema",
                    "name": schema.__name__,
                    "strict": True,
                    "schema": to_strict_json_schema(schema),
                }
            },
        }
        if tools:
            payload["tools"] = tools
        for _ in range(2):  # one more try when a reply doesn't fit the schema
            reply = _parse(await self._send(payload), schema)
            if reply.parsed is not None or reply.tool_calls:
                return reply
        raise ModelError(f"no usable {schema.__name__}")

    async def _send(self, payload: dict) -> Any:
        """Sends one request. The rate limit is shared with other work, so a refusal means wait."""
        for _ in range(MAX_WAITS):
            try:
                return await self._send_once(payload)
            except RateLimitError:
                pause = random.uniform(10, 30)
                self.usage.waited += pause
                await asyncio.sleep(pause)
        return await self._send_once(payload)

    async def _send_once(self, payload: dict) -> Any:
        # Two characters per token overestimates English and JSON, so the reservation is an upper bound.
        most = price(0, 0, len(json.dumps(payload)) // 2, self.max_output)
        call = self.ledger.reserve(most)
        started = time.perf_counter()
        try:
            response = await self._client.responses.create(**payload)
        except Exception as e:
            self.ledger.settle(call, 0.0, error=type(e).__name__, label=self.label)
            raise
        u = response.usage
        cached = u.input_tokens_details.cached_tokens or 0
        written = getattr(u.input_tokens_details, "cache_write_tokens", 0) or 0
        usd = price(u.input_tokens - cached - written, cached, written, u.output_tokens)
        self.ledger.settle(
            call, usd, label=self.label, seconds=round(time.perf_counter() - started, 1)
        )
        self.usage.calls += 1
        self.usage.input_tokens += u.input_tokens
        self.usage.cached_tokens += cached
        self.usage.output_tokens += u.output_tokens
        self.usage.usd += usd
        return response


def _parse(response: Any, schema: type[BaseModel]) -> Reply:
    reply = Reply()
    for item in response.output:
        reply.items.append(item.model_dump(exclude_none=True, exclude={"status"}))
        if item.type == "function_call":
            try:
                arguments = json.loads(item.arguments or "{}")
            except ValueError:
                arguments = {}
            reply.tool_calls.append((item.call_id, item.name, arguments))
        elif item.type == "message" and reply.parsed is None:
            for part in item.content:
                try:
                    reply.parsed = schema.model_validate_json(getattr(part, "text", "") or "")
                    break
                except ValidationError:
                    continue
    return reply


def _openai() -> AsyncOpenAI:
    key = os.environ.get("OPENAI_API_KEY") or dotenv_values(".env").get("OPENAI_API_KEY")
    if not key:
        raise ModelError("OPENAI_API_KEY is not set; run scripts/set-key.sh")
    return AsyncOpenAI(api_key=key, timeout=120, max_retries=2)
