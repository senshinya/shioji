# Layout

Use Column([ids]) for vertical reading order, Row([ids]) for up to six peers, Grid([ids],columns,minWidth) for responsive groups (1–6 columns, 64–640 logical pixels). Card([ids]) groups a subsection. Stack([ids]) is vertical. The host already frames the answer. Limit columns, avoid nested cards and keep the result near its inputs.

Use Heading("title") up to 36 characters, Text("literal"), Badge(value), Divider() and Format("Value: {0}",[value]). Tabs($state,labels,panelIDs,initialIndex) takes equally long lists and a zero-based index. Disclosure(label,bodyID,initiallyOpen) and Popover(label,bodyID) keep supporting explanations optional.

```shioji-ui v1
root = Column([stats, more])
stats = Grid([success, failed], 2, 160)
success = Stat("Passed", 18, "tests")
failed = Stat("Failed", 2, "tests")
more = Disclosure("Scope", note, false)
note = Text("Unit tests only")
```
