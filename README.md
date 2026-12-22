![ferry](ferry-banner.png)

# ferry

ferry turns a plain summary of a messy situation into a line you can say out loud, one that
changes how your listener sees it.

A comparison that only explains gets a nod. A good one argues: it takes the one thing your
listener has wrong and puts it somewhere they cannot get it wrong. ferry is for the times you
understand a problem and cannot find the words that make other people see it. Describe the
situation in plain language and say who is listening. ferry gives back three comparisons, each
short enough to say in a meeting, with the best one last.

The name comes from the word metaphor, which is Greek for "to carry across." A ferry carries
things from one shore to another, and ferry carries your point from your world into your
listener's.

## Install

Install from a clone of this repository:

```sh
go install .
```

## Credentials

ferry calls Claude through the Anthropic Go SDK, which finds credentials on its own. Export
`ANTHROPIC_API_KEY`, or run `ant auth login` once and ferry uses that profile.

## Usage

```sh
# Give the summary as arguments, quoted so the shell keeps it in one piece.
ferry "A memory leak crashes the service every night. We restart it each morning instead of
fixing it, and the fix needs one engineer for a week."

# Read it from a file, aim it at a listener, and name a world you prefer.
ferry --file situation.txt --audience "the finance team" --world farming

# Pipe it in and get JSON for another tool.
pbpaste | ferry --json --pretty

# See everything behind the answer: every image, draft, check, and ranking.
ferry --show-work --file situation.txt
```

Run ferry with no summary at a terminal and it asks for one. Type it, then press Ctrl-D. ferry
has no subcommands, so every argument is summary text, and a summary that starts with "help" or
"version" runs like any other. The summary has to be UTF-8 text of 20,000 bytes or less. ferry
sends all of it or none of it, and it turns away a summary that holds one of the tags it uses to
mark its own text in a prompt, such as `</summary>`.

At a terminal, ferry also prints each step on stderr as it happens, with a live line for the
calls still running, and colors the result. Set `NO_COLOR` to turn color and emoji off. Away from
a terminal it stays quiet, apart from a warning when a draft or its check fails.

When a run does not go as planned, e.g. fewer than three drafts passed or a line could not be
sharpened, ferry says so on stderr in lines that start with `ferry: note:`. With `--json`, the
same words are in `notes` for the run and in `note` for a single comparison, and `finalists`
lists the comparisons best first.

## Flags

| Flag           | Default           | What it does                                                         |
|----------------|-------------------|----------------------------------------------------------------------|
| `--audience`   | see below         | Who will hear the line, e.g. "my director" or "new engineers".       |
| `--world`      | none              | A world you prefer. It gets a draft, and goes first if it holds up.  |
| `--model`      | `claude-opus-5-6` | Claude model ID for every step.                                      |
| `--step-model` | none              | A model for one step, e.g. `scout=claude-fable-5-2`. Repeatable.     |
| `--effort`     | `high`            | Reasoning effort: `low`, `medium`, `high`, `xhigh`, or `max`.        |
| `--file`       | none              | Read the summary from a file. `-` means stdin.                       |
| `--json`       | off               | Print the whole result as JSON, work included.                       |
| `--pretty`     | off               | Indent the `--json` output.                                          |
| `--show-work`  | off               | Print the skeleton, images, drafts, checks, and rankings first.      |
| `--timeout`    | `5m`              | Time limit for one model call, retries included.                     |
| `--log-level`  | `warn`            | Lowest log level written to stderr.                                  |
| `--version`    | off               | Print the version and stop.                                          |

Every flag but `--version` can also come from the environment as `FERRY_<FLAG>`, e.g.
`FERRY_AUDIENCE` or `FERRY_LOG_LEVEL`. A flag on the command line wins over the environment. A
value that does not parse is an error in either place.

`--world` takes up to six worlds. Repeat it or separate worlds with commas. With no `--audience`,
ferry writes for smart listeners who do not know the details.

`--step-model` wins over `--model` for the step it names. The steps are `skeleton`, `scout`,
`draft`, `gate`, `judge`, `sharpen`, and `recheck`. The recheck uses the gate's model unless you
give it its own.

The default model needs 30-day data retention on your Anthropic account. If your account keeps
no data, ferry says so and names a model that works, `--model claude-opus-5-5`.

`--timeout` covers one whole model call. A rate limit or a server error is retried inside that
time, and a call that runs out of time is not sent again.

`--log-level debug` prints one line for each model call with its step, model, stop reason, token
counts, and time taken. No log line ever holds your summary, a prompt, or a reply.

## How it works

Ask a model for a metaphor in one shot and you tend to get "it's like building a house." ferry
takes seven steps.

1. **Skeleton.** It reads the situation and works out what your listener believes that makes the
   wrong choice feel fine, the one thing that would break that belief, and what is really at
   stake. Then it picks what the comparison has to do, e.g. show that the free choice is the one
   that costs, or make a quiet risk felt now.
2. **Scout.** It lists twenty images from very different parts of life and keeps the best six. A
   world you name with `--world` always gets a place.
3. **Draft.** It writes one comparison from each of the six, all at once: a one-liner, and a
   longer version for when you have a moment more.
4. **Gate.** A separate call hears each draft as your listener would and writes down what they
   would conclude. A draft is dropped if it leads to the wrong choice, leaves a false belief,
   makes the loss look small, talks down, needs setting up, or is a line people already know.
5. **Judge.** Two calls rank what passed, the second in the opposite order so no draft wins by
   its place in the list. ferry adds up the ranks and picks three that do not all work the same
   way.
6. **Sharpen.** It cuts each of the three to its strongest wording.
7. **Recheck.** The sharpened wording goes through the gate again, because a rewrite can break
   what the draft got right. If it does not pass, you get the draft that did, and a note.

If fewer than three drafts pass, ferry scouts once more, knowing what failed and why.

Every line ferry prints has passed the gate. The best one also comes with what stands for what,
and all three come with the place a sharp listener would push. Those cover you in the room.

## Privacy

Your summary leaves your machine and goes to Claude. Before you describe anything from your day
job, remove names, company names, and other specifics. ferry prints this reminder on every run,
but it cannot tell what is sensitive and does not scrub anything for you.

## Cost

A clean run makes 22 model calls: one skeleton, one scout, six drafts, six gates, two judges,
three to sharpen, and three to recheck. A second round adds up to 13. A reply that breaks a rule
costs one retry.

Most of the cost is the model's thinking, which grows with `--effort`. Lower `--effort` to spend
less on each call. At `xhigh` and `max`, ferry doubles the room each reply gets, from 16,000 to
32,000 tokens, since thinking counts against it. A reply that still runs out of room is an
error that tells you to lower `--effort`.

A run where nothing holds up still prints the drafts it paid for and why each was dropped.

## Exit codes

| Code | Meaning                                                                 |
|------|-------------------------------------------------------------------------|
| 0    | At least one comparison was printed.                                    |
| 1    | A general failure: a network or file error, or no credentials found.    |
| 2    | A usage problem: a bad flag or setting, or a summary ferry cannot send. |
| 3    | No draft held up. The drafts and the reasons are printed.               |
| 4    | Claude declined the request.                                            |
| 5    | Claude would not accept your credentials.                               |
| 130  | Interrupted with Ctrl-C.                                                |

On code 3, the drafts print as text, or as the partial result with `--json`.
