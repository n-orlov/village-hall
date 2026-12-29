---
name: village-hall
description: Shared work board (Village Hall). Use before the first change of every turn, before risky shared actions, when you need the operator, and when your turn ends.
---
Run `vh help agent` once per session and follow it.
Set your identity per the operator's instructions before the first command:
VH_URL, VH_API_KEY, VH_ACTOR and VH_WAY_BACK.
Check the connection with `vh whoami`.
If `vh` is missing, install it by following INSTALL-AGENT.md in the repository
(https://github.com/n-orlov/village-hall, https://github.com/n-orlov/village-hall/blob/main/INSTALL-AGENT.md).
Every turn:
- `vh now` before the first change; start the task again if your lease ended or expired.
- `vh catchup` at check-in and after a wait.
- End in one true state: finished (`vh finish --done`), waiting (lease kept), needs a human (`vh block`), or paused (`vh finish "paused: where it stands; next step"`).
Asking the operator, with `vh block` (ends your lease, then end your turn) or `vh ask`:
- The question is one sentence; long context goes in `--details` as Markdown (a file, or - for stdin).
- For a decision, give 2 to 4 `--option`s, each with a one-line `--desc` naming its trade-off, and no "Other" option: the person can always write a note.
- `--recommend` the one you prefer, with the reason in its description; one only, unless `--multi`.
- `--multi` when the options do not exclude each other.
- Read the picks and the note in the answer (`vh ask show A3`): a note can qualify or override the picks.

Example, where more than one option can be picked:

    vh block shop-12 "Which of these should go into the Friday release?" --multi \
      --option "search filters" --desc "asked for most, so worth the quiet hour its index rebuild needs" \
      --option "CSV export" --desc "reviewed and ready, so no risk to Friday; only one customer wants it" \
      --option "new checkout" --desc "the bigger win, but its payment tests have run only once" \
      --recommend "search filters" --recommend "CSV export"
