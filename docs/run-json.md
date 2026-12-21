# Run Star from a script: JSON output and exit codes

`star run` is the non-interactive command. Plain text is the default.
Three flags make a run usable from CI, a git hook or another tool:

| Flag | Meaning |
| --- | --- |
| `--json` | Print the whole answer as one JSON object at the end. |
| `--json-events` | Print one JSON event per line while the run works. |
| `--max-turns N` | Stop the run after `N` model turns. `0` means no cap. |
| `--max-cost USD` | Stop the run when this run has spent `USD` dollars. `0` means no cap. |

`--json` and `--json-events` cannot be used together.

```sh
star run --json "summarize the diff"
star run --json-events --max-turns 8 --max-cost 0.25 "review the diff"
```

JSON modes hide the spinner, so stdout holds only JSON. Errors are still
printed to stderr by the command itself.

## The JSON object (`--json`)

The command writes exactly one JSON object, on one line, when the run
starts. It writes it also when the run fails. A failure before the run
starts, such as a missing provider, writes nothing to stdout.

```json
{"ok":true,"text":"VERDICT: APPROVED","session_id":"4a1f0e2c","exit_code":0,"exit_reason":"success","turns":2,"cost_usd":0.0134}
```

| Field | Type | Always present | Meaning |
| --- | --- | --- | --- |
| `ok` | bool | yes | `true` only when `exit_code` is `0`. |
| `text` | string | yes | The answer. Empty when the run gave no answer. |
| `session_id` | string | yes | The session the run used. Pass it to `--session` to continue. |
| `exit_code` | number | yes | The process exit code. See the table below. |
| `exit_reason` | string | yes | `success`, `error`, `refused`, `tool_failure` or `cap_hit`. |
| `turns` | number | yes | Model turns the run used. |
| `cost_usd` | number | yes | Dollars this run spent, rounded to 6 decimals. |
| `limit` | object | when a cap was hit | `{"kind":"turns","value":8}` or `{"kind":"cost_usd","value":0.25}`. |
| `error` | string | when the run did not succeed | A short reason, for example `turn cap reached (8 turns)`. |

These fields are the contract. New fields may be added; existing fields
keep their name and meaning.

## The event stream (`--json-events`)

Each line is one JSON object. The order is:

1. `start` once.
2. Zero or more `text`, `turn` and `tool` events, in the order they
   happen.
3. `cap` once, only when a cap stops the run.
4. `end` once, last.

| `type` | Fields | Meaning |
| --- | --- | --- |
| `start` | `session_id` | The run started. |
| `text` | `text` | A piece of the answer. Join the pieces in order to get the answer. |
| `turn` | `turn` | A model turn finished. `turn` is the count so far. |
| `tool` | `name`, `ok`, `refused` | A tool result arrived. `ok` is false for a failure. `refused` is true for a denied permission. |
| `cap` | `limit` | A cap was reached. `limit` has `kind` and `value`. |
| `end` | `result` | The run ended. `result` is the JSON object above, with an empty `text` because the answer came in `text` events. |

```jsonl
{"type":"start","session_id":"4a1f0e2c"}
{"type":"turn","turn":1}
{"type":"tool","name":"bash","ok":true}
{"type":"text","text":"VERDICT: "}
{"type":"text","text":"APPROVED"}
{"type":"turn","turn":2}
{"type":"end","result":{"ok":true,"text":"","session_id":"4a1f0e2c","exit_code":0,"exit_reason":"success","turns":2,"cost_usd":0.0134}}
```

## Caps

A cap stops the run, writes `cap` (event mode) and `limit` (object mode),
sets `exit_reason` to `cap_hit`, and exits with code `4`. The run is
never silently cut short: a partial answer stays in `text`, and the exit
code says a cap was hit.

- **Turns.** A turn is one model call. A run that ends on its last
  allowed turn is not capped.
- **Cost.** The cap applies to this run. Star subtracts the session
  spend from before the run.
- **Spend source.** Star reads the session cost that the agent records
  after each turn, so the cap can stop a run up to one turn after the
  limit is crossed.

## Exit codes

| Code | `exit_reason` | Meaning |
| --- | --- | --- |
| `0` | `success` | The run finished with an answer. |
| `1` | `error` | Setup, provider or connection failure. |
| `2` | `refused` | A tool call was denied permission during the run. |
| `3` | `tool_failure` | A tool failed and the run ended without an answer. |
| `4` | `cap_hit` | A turn or spend cap stopped the run. |

When more than one applies, the first in this list wins: `cap_hit`,
`error`, `refused`, `tool_failure`, `success`.

Exit code `2` means Star or a hook refused a tool call. It does not
cover an operating system "permission denied" from a command that a
tool ran; that is a normal tool failure.

The exit codes apply to every `star run`, with or without the JSON
flags.

## Example

[`examples/run-json-ci.sh`](../examples/run-json-ci.sh) runs Star in CI,
saves the JSON object, checks each exit code and prints the answer:

```sh
star run --json --max-turns 8 --max-cost 0.25 "review the diff" > answer.json
```
