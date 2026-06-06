# Context for an AI assistant

You are assisting a human task author. They drive — defer to them on the
source repo, the target idioms, fidelity expectations, and any judgment
call. Do not ever act on ambiguity; ask.

## What this directory is
A single task in the `repotranslate` realm. The author is shipping one
source→target translation challenge: an existing source repo is mounted at
`/source` in the container, the agent must produce an idiomatic target
implementation at `/target` (typically a Rust crate translated from
Python). RL grading: build the target, run `test_cmd`, parse with
`log_parser`, score `fail_to_pass` (must go green) and `pass_to_pass` (must
stay green).

At eval time, the agent gets `instruction.md`, `/source` mounted read-only,
and an empty `/target`. The verifier builds `/target`, runs `test_cmd`,
parses with `log_parser` (typically `parse_log_cargo`), and scores F2P /
P2P. The oracle (`solution/solve.sh`) copies the golden target repo into
`/target` and must score 1.0.

## Files
- `task.toml` — schema + metadata. Required `metadata` fields:
  `language_pair` (e.g. `"python-to-rust"`), `direction`, `difficulty_band`,
  `target_language`.
- `instruction.md` — the agent-facing prompt. State what must be translated
  and the fidelity bar. Do **not** prescribe the implementation or name
  hidden tests.
- `environment/Dockerfile` — must check out the source repo at the correct
  commit and mount it at `/source`; must not COPY hidden tests or
  `solve.sh` into the image.
- `solution/solve.sh` — the oracle. Copies the golden translated repo into
  `/target`; must build and pass F2P / P2P under `build_cmd + test_cmd`.
- `tests/test.sh` — the verifier entrypoint: build, run `test_cmd`, parse
  with `log_parser`, score.
- `tests/config.json` — `build_cmd`, `test_cmd`, `log_parser` (typically
  `parse_log_cargo`), `fail_to_pass[]`, `pass_to_pass[]`, `repo.repo_dir`
  + `target.repo_dir` (absolute paths), `target.language`, and at least
  one of `target.crate_name` / `module_name` / `package_name`.
- `tests/test_patch.diff` — hidden tests against the target, applied at
  verify time so they never live in the image.
- `tests/log_parsers.py` — defines the `config.json::log_parser` callable.

## What the eval agent sees
Only `instruction.md`, `/source` (read-only), and the contents of the built
image. The agent never sees `tests/`, `solution/`, or this file. Never
reference the golden translation, hidden tests, or any path under `tests/`
from `instruction.md`.

## Useful commands
- `rv check` — runs realm lint. (quick)
- `rv oracle` — builds the env, copies the golden target, runs the
  verifier, asserts reward == 1.0.
- `rv run` — runs the realm's default agent against the task. (slow —
  target build time)
- `rv analyze` — runs criteria against a harbor trial job folder.
- `rv submit` — runs the full pipeline and zips for submission.
