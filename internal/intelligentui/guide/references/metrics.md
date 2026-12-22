# Metrics

Stat(label,number,unit) accepts numeric results only. Keep units in the third argument. Use Format for sentences and dates. Meter(capacity,reserved,used,unit) expects positive integer capacity, a fixed reserve from zero through capacity and nonnegative usage. Explain the basis of an estimate above the block.

```shioji-ui v1
root = Column([jobs, usage, left])
jobs = Slider($jobs, 1, 10, 4, "Parallel jobs")
usage = Meter(32, 8, used, "GB")
left = Stat("Available after reserve", free, "GB")
used = Multiply($jobs, 3)
free = Subtract(24, used)
```
