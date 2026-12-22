# Complete patterns

These are illustrative values. Substitute only supported inputs and verified observations.

## Select failing tests for a follow-up

```shioji-ui v1
root = Column([groups, cases, ask])
groups = SegmentedControl($group, ["全部","Queue","Sync"], "全部")
cases = CheckList($picked, $group, 2)
ask = Ask([cases])
a = Item(cases, "TestOrder", "Queue", "Unexpected order", 200, true)
b = Item(cases, "TestReconnect", "Sync", "Timed out", 3000, false)
```

## Compare runtime and inspect the mean

```shioji-ui v1
root = Column([mean, chart, rows])
mean = Stat("Mean", average, "ms")
chart = Chart("bar", runs, "name", ["ms"], "ms")
rows = Table(runs, ["name","ms"], "name")
average = Mean(runs, "ms")
runs = Data(["name","ms"], "name", 2)
a = Record(runs, ["Cold",420])
b = Record(runs, ["Warm",120])
```

## Explore daily cost with an assumed unit price

```shioji-ui v1
root = Column([hours, price, total])
hours = Slider($h, 1, 24, 8, "Hours per day")
price = NumberInput($rate, 1, 20, 3, "USD per hour")
total = Stat("Estimated daily cost", cost, "USD")
cost = Multiply($h, $rate)
```
