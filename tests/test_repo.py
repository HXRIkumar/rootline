"""Guards on the repository itself."""

import subprocess
from pathlib import Path

ROOT = Path(__file__).parent.parent


def test_secrets_and_benchmark_data_are_ignored():
    for path in (".env", "data/answers/itbench.jsonl", "data/itbench/x.parquet"):
        done = subprocess.run(["git", "check-ignore", "-q", path], cwd=ROOT)
        assert done.returncode == 0, f"{path} could be committed by accident"
