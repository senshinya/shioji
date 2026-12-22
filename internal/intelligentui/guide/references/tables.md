# Data and selection

Data(columns,keyColumn,rowCount) has up to 16 columns and 512 rows, subject to the total declaration budget. Record(dataID,values) adds one row of typed literals in column order. Keep keys unique. Table(source,columns,keyColumn) presents the records.

Snapshot(alias,columns) may read an authorized CSV or JSON attachment from this turn only. Use an identifier-safe file stem, or "data" for one attachment. Never pass a path, URL, credential or arbitrary file. At most two distinct aliases. Validation does not read snapshots.

Filter(source,column,value,allChoice) matches a single choice. FilterIn(source,column,$selection) accepts multiple. MapColumn(source,newColumn,expression) computes a column using Field("name") in row context. GroupSum(source,groupColumn,numericColumns), Sort(source,column,"asc" or "desc") and Take(source,count) transform rows. Use Count(source) or Sum, Mean, Median, MinOf, MaxOf with a source and numeric column. Percentile(source,column,integerPercent) accepts 0–100.

```shioji-ui v1
root = Column([group, rows])
group = Select($area, ["All","API","CLI"], "All", "Component")
rows = Table(filtered, ["id","area","ms"], "id")
filtered = Filter(data, "area", $area, "All")
data = Data(["id","area","ms"], "id", 2)
a = Record(data, ["load","API",240])
b = Record(data, ["parse","CLI",60])
```

CheckList($selection,$group,count) accepts up to 12 items. Use a SegmentedControl with "全部" for all groups. Each Item(listID,uniqueTitle,group,detail,durationMs,selected) needs an existing group other than "全部".
