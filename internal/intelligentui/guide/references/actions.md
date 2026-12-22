# Human actions

Use at most one of each action. Reset([controlIDs]) restores defaults. Copy, AppendDraft and Ask take a list of visible control, form, numeric Stat, CheckList or LineChart IDs. Do not export hidden details, arbitrary text, formulas, whole tables or values from tab panels. AppendDraft adds an editable summary without sending. Ask opens a preview and requires explicit user confirmation for a new turn. Never treat either as permission to run a command or apply a change.

```shioji-ui v1
root = Column([limit, result, actions])
limit = Slider($jobs, 1, 8, 2, "Parallel jobs")
result = Stat("Estimated usage", usage, "GB")
actions = Row([reset, draft])
usage = Multiply($jobs, 3)
reset = Reset([limit])
draft = AppendDraft([limit, result])
```
