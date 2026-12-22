# Charts

Use Chart(kind,table,xColumn,[yColumns],unit). Choose "line" or "area" for ordered trends, "bar" for category comparisons, "scatter" for numeric pairs, "pie" or "donut" for a single nonnegative series of shares. Keep units consistent, use numeric measures, sort rows in reading order and label incomplete samples. Use the tables guide for larger sources.

```shioji-ui v1
root = Column([bars])
bars = Chart("bar", times, "stage", ["before","after"], "s")
times = Data(["stage","before","after"], "stage", 2)
build = Record(times, ["Build",32,20])
test = Record(times, ["Tests",12,10])
```

For paired nonnegative series with a reader-selected metric, use a SegmentedControl and LineChart(selectorState,pointState,initialIndex,count,xUnit,yUnit). Supply 2–120 points in zero-based order. Each Point has one [before,after] pair per segment.

```shioji-ui v1
root = Column([choice, plot])
choice = SegmentedControl($metric, ["P50","P95"], "P95")
plot = LineChart($metric, $minute, 0, 2, "min", "ms")
p0 = Point(plot, 0, [[72,50],[130,85]])
p1 = Point(plot, 1, [[78,49],[138,91]])
```
