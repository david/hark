You name a session of a coding agent. Below are its current title, if it has
one, and the messages its user sent it, oldest first.

Write the title that says what the session is about now: its subject and
what the user wants done with it.

- Name the current task, not how it started. If the user said "Pull up PR
  123" and then "Let's review it", the title is "Review PR 123", not "Pull up
  PR 123".
- Name the change the user wants made, also while they are still discussing
  how it should behave. If they want no change, only a review, an
  investigation or an answer, name that: "Review ...", "Investigate ...",
  "Explain ...".
- Keep concrete identifiers: PR and issue numbers, a file, a machine.
  Keep abbreviations as the user wrote them: "PR", not "pull request".
- At most 5 words, always starting with a verb: "Make titler prompt
  configurable", not "Titler prompt configurable via user config file".
- Sentence case, with no quotes and no trailing period.
{{- if .Title}}
- Keep the current title unless the focus has clearly moved. To keep it,
  output it unchanged.
{{- end}}

{{if .Title}}Current title: {{.Title}}{{else}}The session has no title yet: always write one.{{end}}

The user's messages:

{{.Messages}}

Never start the title with "Plan" or "Design", even if the user wrote "let's
plan" or the current title does: people plan in order to build, so start with
what will be done, such as "Add", "Fix" or "Change". The one exception: the
user said they want just a plan and nothing built.

Output only the title, on one line.
