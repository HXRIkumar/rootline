import json

import pytest

from rootline.evals import readme

SUMMARY = {
    "incidents": 2,
    "runs": 6,
    "right": 0.75,
    "right_low": 0.5,
    "right_high": 1.0,
    "always_right": 0.5,
    "right_when_sure": None,
    "evidence_real": 1.0,
    "evidence_relevant": 0.9,
    "usd_mean": 0.003,
    "seconds_median": 8,
    "by_incident": {"4": 1.0, "6": 0.5},
}
EMPTY = "".join(
    f"<!-- {n}:start -->\nold\n<!-- {n}:end -->\n"
    for n in ("benchmark", "by-incident", "live", "fixes")
)


def test_numbers_come_from_the_result_files(tmp_path):
    (tmp_path / "final").mkdir()
    (tmp_path / "live").mkdir()
    (tmp_path / "final" / "summary.json").write_text(json.dumps({"rootline": SUMMARY}))
    fault = {"fault": "x", "what": "A bad limit.", "right": False, "report": {"sure": False}}
    (tmp_path / "live" / "x.json").write_text(json.dumps(fault))
    (tmp_path / "fixes").mkdir()
    fixed = {
        "what": "A bad scale.",
        "fix": {"name": "a", "changes": ["/spec/template/spec/replicas: 0 => 1"]},
        "outcome": {
            "phase": "Fixed",
            "appliedAt": "2026-01-01T00:00:00Z",
            "quietSince": "2026-01-01T00:00:42Z",
        },
    }
    (tmp_path / "fixes" / "a.json").write_text(json.dumps(fixed))
    useless = fixed | {"outcome": {"phase": "RolledBack"}, "what": "A wrong guess."}
    (tmp_path / "fixes" / "b.json").write_text(json.dumps(useless))
    text = readme.fill("before\n" + EMPTY + "after\n", tmp_path)
    assert "1.5 of 2 (50% to 100%)" in text and "$0.0030" in text and "| 6 | 50% |" in text
    assert "| A bad limit. |" in text and "**no**" in text  # a miss is shown like a success
    assert "| A bad scale. | `replicas`: 0 => 1 | 42 s | Fixed |" in text
    assert "| A wrong guess. | `replicas`: 0 => 1 | – | Didn't help, so it was taken back |" in text
    assert "old" not in text and text.startswith("before") and text.endswith("after\n")
    assert readme.fill(text, tmp_path) == text


def test_a_missing_marker_is_an_error(tmp_path):
    with pytest.raises(ValueError, match="benchmark"):
        readme.fill("nothing here", tmp_path)
