# Native answers in Shioji

Choose by the reader's task. A short answer or a few records usually need only Markdown. Give the useful conclusion before the UI. Do not repeat its rows or wrap ordinary prose in a card.

| Reader needs | Use | Reference |
| --- | --- | --- |
| See a result, ratio or capacity | Stat and Meter | metrics |
| Compare values or follow a trend | Chart or paired LineChart | charts |
| Inspect records or select failures | Table, Filter or CheckList | tables |
| Explore assumptions | Slider or Form with derived results | controls, expressions |
| Understand a process or geometry | Flow or Drawing | drawing |
| Compare views or see optional detail | Tabs or Disclosure | layout |
| Reuse a selection | AppendDraft or confirmed Ask | actions |

Open the linked reference for a family, or call shioji_ui_guide with its name as topic. The streaming reference describes declaration order. The examples reference contains complete patterns. Illustrative numbers in this guide are never evidence for a user's task.

## Format

After prose emit at most two top-level fenced blocks. Open with three backticks immediately followed by `shioji-ui v1` and the closing line is three backticks. No indentation. Write a single declaration per line. Always begin with root = Column([...]). Reference nodes by ID and state by $name. Forward references are allowed. Declare visible components before formulas and rows. Keep prior lines stable.

Example with an explicit assumption of 3 GB per job:

```shioji-ui v1
root = Column([jobs, total])
jobs = Slider($n, 1, 8, 2, "Parallel jobs")
total = Stat("Estimated memory", used, "GB")
used = Multiply($n, 3)
```

## Before sending

- Use real measurements or clearly labeled assumptions. Include units. Do not use controls unless the reader can change a result or make a choice.
- IDs start with a lowercase ASCII letter, then ASCII letters, digits or underscores, up to 32 characters. Use unique IDs, one owner per state and JSON double quotes around nonempty strings. Use separate declarations for intermediate results. No nested calls, comments, arbitrary code, links or automatic actions.
- Use each declaration. Each visible node appears in one layout position only. Maximum 8 layout levels, 192 declarations, 256 references and 32 KiB per block. Keep text concise and prefer a single column on narrow screens.
- Check the signatures below. For tricky logic you may call shioji_ui_guide with source set to the unfenced body, using only non-sensitive values. It will not load attachments. Do not wait for a preview tool before streaming a routine answer.
