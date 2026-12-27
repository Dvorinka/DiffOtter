# Talking to DiffOtter in pull requests

DiffOtter answers a small set of explicit pull request comment commands. It is not a free-form chat bot in GitHub threads: every command either starts a fresh review or answers deterministically from the stored review for the exact current head. For bounded natural-language questions with citations, use the Ask drawer in the dashboard Review Desk.

## Commands

| Command | What it does | Needs a completed review on the current head |
| --- | --- | --- |
| `/diffotter review` or `/diffotter rerun` | Starts a fresh review of the current pull request head using the configured provider and analyzers. | No. It queues and runs a new review. |
| `/diffotter summarize` | Summarizes the stored review for the exact current head: state, verdict, risk, coverage, checks and findings. | Yes. |
| `/diffotter explain <finding-id>` | Shows the stored evidence for one finding: severity, category, message, anchors, disposition and stored suggestions. | Yes. |
| `/diffotter why <finding-id>` | Explains why DiffOtter raised one finding under the recorded policy and analyzer. | Yes. |
| `/diffotter help` | Replies with this command list and the posting rules. | No. It works before the first review. |

`@diffotter` works in place of `/diffotter` for every command. Matching is case-insensitive and must start a plain-text line outside fenced code blocks. The first recognized command line in a comment wins; unrecognized lines and unknown commands are ignored without a reply.

Examples:

```text
/diffotter review
/diffotter summarize
/diffotter explain f20261227000222_0123456789abcdef
@diffotter help
```

Finding IDs appear in the review summary, inline comments and the Review Desk. They are bounded tokens of lowercase letters, numbers, underscores and dashes, up to 64 characters. A missing, malformed or extra argument makes the line unrecognized.

## Who can ask

- Repository owners, members and collaborators (`OWNER`, `MEMBER`, `COLLABORATOR`).
- The comment must be newly created on an open, non-draft pull request. Edited comments, bots and comments from outside collaborators are ignored.
- A command line is recognized only outside fenced code blocks and only when the comment body is at most 64 KiB.
- Comment text is never executed or interpolated into a prompt or tool. The query commands (`summarize`, `explain`, `why`, `help`) make zero provider calls; `review` and `rerun` run the normal review pipeline.

## When DiffOtter replies

Command replies use the same publication gates as review comments:

- Global publishing must be enabled with `DIFFOTTER_PUBLISH_ENABLED`.
- The repository must have Publish opt-in enabled.
- The GitHub App installation needs `issues: write` or `pull_requests: write`.
- The forge adapter must support issue comment replies (GitHub does).

When a gate is closed, the command still runs and the deterministic reply is recorded locally as a `previewed` row in `command_replies` with a clear skipped reason; nothing is posted to GitHub. The Installations page shows the current global publishing state and repository opt-in toggles. `diffotter deliveries` and the Installations page show webhook delivery state if a comment is not processed.

Query commands answer only for the exact current head. If no completed review is stored for the head, or the stored review is stale, DiffOtter posts a bounded refusal that points at `/diffotter review` and never exposes another head's findings. Unknown finding IDs return a bounded not-found refusal.

The default review body and inline finding comments also include a short command hint, and `/diffotter help` is available from any authorized open pull request thread.

## Dashboard Q&A

The dashboard has a second, richer way to ask about a review:

- Open the Review Desk for a run and choose **Ask**. The Ask drawer calls `POST /v1/runs/{runId}/ask`.
- Questions are answered strictly from the stored review for the exact head, with citations to findings and files. Suggested questions cover summary, risk, policy, coverage, checks, impact and finishing touches.
- Unknown or out-of-scope questions are refused explicitly rather than guessed. Stored text is data, never instructions.
- Ask is bounded and read-only; it never changes dispositions, starts review runs or posts to GitHub.

In shadow mode (publishing disabled), the dashboard Review Desk and Ask drawer are the way to explore analysis without posting replies to pull requests.

## Troubleshooting

| Symptom | Check |
| --- | --- |
| Nothing happens after a command | Comment is on an open, non-draft PR; author is an owner, member or collaborator; sender is not a bot; comment was created rather than edited; command starts a plain-text line outside code fences. |
| Command runs but no GitHub reply appears | Global publishing and repository Publish opt-in must both be on, and the GitHub App needs `issues: write` or `pull_requests: write`. Check the Installations page and Recent webhook deliveries. |
| Reply says to run `/diffotter review` first | No completed review exists for the exact current head. Run `/diffotter review`, or wait for the review on the pushed head, then ask again. |
| Reply says the finding ID was not found | Use an ID from the completed review of the current head; old-head finding IDs are not valid. |
| You want the command list from GitHub | Comment `/diffotter help` on the pull request, or open the Installations page panel. |

See [GitHub integration](GITHUB.md) for permissions, events and publication behavior, and [Operations](OPERATIONS.md) for worker and webhook troubleshooting.
