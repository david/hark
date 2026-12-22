---
name: hark-model-choice
description: "How to choose a subagent's model and effort in hark: model tiers, effort levels, when to raise either, and the model names to use on each runtime. Use it whenever you pick --model or --effort for a hark session, including spawned subagents, reviewers and planning sessions, even when the user did not name either."
---

# Choosing a model and effort

Every hark session takes `--model` and `--effort`; pick both for the task you
are launching instead of reusing one choice everywhere.

On the `claude-code` runtime the models are `haiku`, `sonnet` and `opus`:

- **Haiku**: high-volume, well-specified work: searches, counts, inventories,
  mechanical edits that follow a pattern already shown.
- **Sonnet**: the default for everyday coding, research and tool use.
- **Opus**: complex or long autonomous work: large refactors, cross-cutting
  design, subtle debugging, work where a wrong call is costly.

Efforts are `default` (the model's own), `low`, `medium`, `high`, `xhigh` and
`max`; a level the model lacks is lowered. Lower the effort before dropping a
tier, and raise it before moving up: effort is the cheaper dial. Start cheap
for mechanical or parallel work (for example `--model sonnet --effort low`) and
upgrade only on a concrete gap: a check fails or the result misses the brief.
Where accuracy matters more than cost, start strong. Say the model and effort
you picked and why in one line when you report the launch. When the plan
itself is the hard part, delegate it to an Opus planning subagent. Choose a
reviewer's model and effort by how complex the change is.

On a runtime other than `claude-code`, the Claude tier names don't apply:
pick from the models the user's system prompt names for that role (cheap,
standard or strong), and an effort the model takes, falling back to `default`.
