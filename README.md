![ferry](ferry-banner.png)

# ferry

ferry turns a plain summary of a messy situation into a line you can say out loud, one that
changes how your listener sees it.

ferry gives you a comparison first, with the plain version beside it. When no comparison holds up,
it gives you the plain version and says so.

A comparison works when someone in the picture is doing the same thing you are, for the same
reason, where everyone can see it is wrong:

> We approve changes we haven't read. That's signing as the witness to something you didn't see.

The plain version says it straight, with no picture:

> Every year we complain about the price, and then we sign. They've learned that complaining is all
> we do.

ferry is for the times you understand a problem and cannot find the words that make other people
see it. Describe the situation in plain language and say who is listening. ferry gives back up to
three lines, each short enough to say in a meeting, with the one to say last.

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

When a run does not go as planned, e.g. no comparison passed or a line could not be sharpened, ferry
says so on stderr in lines that start with `ferry: note:`. It also tells you there when the judges
preferred the plain version. With `--json`, the same words are in `notes` for the run and in `note`
for a single line. `finalists` lists the lines in the order shown, the one to say first, which is
not always the one the judges ranked best. A plain line has an empty `world` and no `mappings`.

## Flags

| Flag           | Default           | What it does                                                         |
|----------------|-------------------|----------------------------------------------------------------------|
| `--audience`   | see below         | Who will hear the line, e.g. "my director" or "new engineers".       |
| `--world`      | none              | A world you prefer. It gets a draft and goes first if it passes.     |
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

`--world` takes up to six worlds. Repeat it or separate worlds with commas. A comparison from a
world you named comes first when it passes the checks. If you name several, the best two show at
most, since the plain version keeps a place. With no `--audience`, ferry writes for smart listeners
who do not know the details.

`--step-model` wins over `--model` for the step it names. The steps are `skeleton`, `plain`,
`scout`, `draft`, `hear`, `gate`, `judge`, `sharpen`, and `recheck`. The recheck uses the gate's
model unless you give it its own.

The default model needs 30-day data retention on your Anthropic account. If your account keeps
no data, ferry says so and names a model that works, `--model claude-opus-5-5`.

`--timeout` covers one whole model call. A rate limit or a server error is retried inside that
time, and a call that runs out of time is not sent again.

`--log-level debug` prints one line for each model call with its step, model, stop reason, token
counts, and time taken. No log line ever holds your summary, a prompt, or a reply.

## How it works

Ask a model for a metaphor in one shot and you tend to get "it's like building a house." ferry
takes nine steps.

1. **Skeleton.** It reads the situation and works out what people are doing, why it feels fine to
   them, and what it quietly undoes. It also works out what your listener believes and the one
   thing that would break that belief.
2. **Plain.** It says the situation straight, in two different lines with no picture.
3. **Scout.** It lists ten scenes of people doing the same thing for the same reason, and keeps
   four at most. It may keep none. A world you name with `--world` always gets a place,
   unless the thing people ignore is a warning and so is every scene found there.
4. **Draft.** It writes one comparison from each scene it kept: a one-liner, and a longer version
   for when you have a moment more. The real problem stays in the line.
5. **Hear.** A separate call gets each one-liner and your audience, and nothing about the
   situation. It says what the line is about, which words told it so, and whether the people in it
   sound as if they knew what they were doing.
6. **Gate.** Another call hears each line as your listener would and writes down what they would
   conclude. A line is dropped if the stranger could not tell what it was about, if the people in
   the picture are doing something different, if the picture is a warning and so is the thing
   people are really ignoring, if honest people come across as knowing, if it leads to the wrong
   choice or a false belief, if it makes the loss look small or talks down, if the picture
   is something nobody really does or has too much in it to follow in one hearing, or if people
   have heard it before. A comparison with too much in it gets one try at a lighter picture. When
   only the longer version has a bad picture, it is written again once, and if that fails too you
   get the one-liner on its own.
7. **Judge.** Two calls rank the plain lines and the comparisons together, the second in the
   opposite order so no line wins by its place in the list. ferry adds up the ranks. The
   best comparison comes first, then the best plain line, then the next comparison. If both calls
   put the plain line ahead of that first comparison, ferry says so and leaves the choice to you.
8. **Sharpen.** It cuts those three to their strongest wording.
9. **Recheck.** The sharpened wording is heard and gated again, because a rewrite can break what
   the draft got right. If it does not pass, you get the draft that did, and a note.

If no comparison passes, ferry scouts once more, knowing what failed and why. If none passes then
either, a plain line that passed comes first.

Every line ferry prints has passed the gate, and comes with the place a sharp listener would push.
When a comparison comes first, you also get what stands for what. Those cover you in the room.

## Privacy

Your summary leaves your machine and goes to Claude. Before you describe anything from your day
job, remove names, company names, and other specifics. ferry prints this reminder on every run,
but it cannot tell what is sensitive and does not scrub anything for you.

## Cost

A clean run that keeps four scenes makes 30 model calls: one skeleton, one for the plain lines, one
scout, four drafts, six to hear, six gates, two judges, three to sharpen, three to hear those, and
three to recheck. A second round runs only when no comparison has passed, and adds up to 13. A reply that
breaks a rule costs one retry, a longer version that has to be reworded in the check costs two calls,
and a comparison that has to be made lighter costs three.

Seven measured runs of four situations on the default model and effort made 25 to 31 calls and cost 56
to 71 cents each. Yours will vary with the length of the summary and what the checks turn up.

Most of the cost is the model's thinking, which grows with `--effort`. Lower `--effort` to spend
less on each call. At `xhigh` and `max`, ferry doubles the room each reply gets, from 16,000 to
32,000 tokens, since thinking counts against it. A reply that still runs out of room is an
error that tells you to lower `--effort`.

A run where nothing holds up still prints the drafts it paid for and why each was dropped.

## Known limits

- The same summary can put a different line first each time you run it. Run it again if you want
  more to choose from, and pick the line you would really say.
- When only the longer version of a line compares one warning to another, ferry rewords it once.
  Automated tests cover that step, but it has not come up yet in a real run.

## Exit codes

| Code | Meaning                                                                 |
|------|-------------------------------------------------------------------------|
| 0    | At least one line was printed.                                          |
| 1    | A general failure: a network or file error, or no credentials found.    |
| 2    | A usage problem: a bad flag or setting, or a summary ferry cannot send. |
| 3    | No draft held up. The drafts and the reasons are printed.               |
| 4    | Claude declined the request.                                            |
| 5    | Claude would not accept your credentials.                               |
| 130  | Interrupted with Ctrl-C.                                                |

On code 3, the drafts print as text, or as the partial result with `--json`.
