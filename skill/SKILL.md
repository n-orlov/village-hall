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
