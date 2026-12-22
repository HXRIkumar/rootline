import asyncio
import json
from types import SimpleNamespace as NS

import httpx
import pytest
from openai import RateLimitError
from pydantic import BaseModel

from rootline import llm
from rootline.llm import HARD_LIMIT_USD, BudgetExceeded, Ledger, Luna, price


class Answer(BaseModel):
    text: str


class FakeOpenAI:
    """Replies with the given texts, and records what was sent."""

    def __init__(self, *texts, output_tokens=100):
        self.texts, self.sent, self.output_tokens = list(texts), [], output_tokens
        self.responses = self

    async def create(self, **payload):
        self.sent.append(payload)
        await asyncio.sleep(0)
        text = self.texts.pop(0) if len(self.texts) > 1 else self.texts[0]
        if isinstance(text, Exception):
            raise text
        item = NS(
            type="message", content=[NS(text=text)], model_dump=lambda **_: {"type": "message"}
        )
        details = NS(cached_tokens=400, cache_write_tokens=0)
        usage = NS(
            input_tokens=1000, input_tokens_details=details, output_tokens=self.output_tokens
        )
        return NS(output=[item], usage=usage)


def ask(luna):
    return luna.ask("system", [{"role": "user", "content": "hi"}], Answer)


def test_cost_is_recorded(tmp_path):
    ledger = Ledger(tmp_path / "l.jsonl")
    luna = Luna(ledger, FakeOpenAI('{"text": "ok"}'))
    assert asyncio.run(ask(luna)).parsed == Answer(text="ok")
    assert luna.usage.usd == pytest.approx(price(600, 400, 0, 100))
    assert ledger.spent() == pytest.approx(luna.usage.usd, abs=1e-6)


def test_nothing_is_sent_past_the_limit(tmp_path):
    ledger = Ledger(tmp_path / "l.jsonl", limit=0.001)
    fake = FakeOpenAI('{"text": "ok"}')
    with pytest.raises(BudgetExceeded):
        asyncio.run(ask(Luna(ledger, fake)))
    assert fake.sent == [] and ledger.spent() == 0


def test_parallel_calls_cannot_pass_the_limit_together(tmp_path):
    ledger = Ledger(tmp_path / "l.jsonl", limit=0.01)
    fake = FakeOpenAI('{"text": "ok"}', output_tokens=4000)

    async def many():
        return await asyncio.gather(
            *(ask(Luna(ledger, fake)) for _ in range(20)), return_exceptions=True
        )

    results = asyncio.run(many())
    assert any(isinstance(r, BudgetExceeded) for r in results)
    assert 0 < ledger.spent() <= 0.01


def test_the_limit_cannot_be_raised_by_an_argument(tmp_path):
    assert Ledger(tmp_path / "l.jsonl", limit=100).limit == HARD_LIMIT_USD


def test_a_failed_call_releases_its_reservation(tmp_path):
    ledger = Ledger(tmp_path / "l.jsonl")
    with pytest.raises(TimeoutError):
        asyncio.run(ask(Luna(ledger, FakeOpenAI(TimeoutError()))))
    assert ledger.spent() == 0
    assert json.loads(ledger.path.read_text().splitlines()[-1])["error"] == "TimeoutError"


def test_a_reply_that_does_not_fit_is_asked_again(tmp_path):
    fake = FakeOpenAI("not json", '{"text": "ok"}')
    luna = Luna(Ledger(tmp_path / "l.jsonl"), fake)
    assert asyncio.run(ask(luna)).parsed.text == "ok"
    assert luna.usage.calls == 2


def test_a_rate_limit_is_waited_out_without_paying(tmp_path, monkeypatch):
    pauses = []

    async def no_sleep(seconds):
        if seconds:
            pauses.append(seconds)

    monkeypatch.setattr(llm.asyncio, "sleep", no_sleep)
    refused = httpx.Response(429, request=httpx.Request("POST", "https://example.test"))
    limit = RateLimitError("slow down", response=refused, body=None)
    luna = Luna(Ledger(tmp_path / "l.jsonl"), FakeOpenAI(limit, limit, '{"text": "ok"}'))
    assert asyncio.run(ask(luna)).parsed.text == "ok"
    assert len(pauses) == 2 and luna.usage.waited == sum(pauses) and luna.usage.calls == 1
