# Expressions

Use an ID for a computed value and $name for live state. Separate each operation into its own declaration. Add, Subtract, Multiply, Divide, Power, Min and Max take two numeric operands. Guard zero divisors. Round(value,places) allows 0–4 places. Clamp(value,min,max) bounds a result. If(condition,yes,no), Equal, Less, And, Or and Not form conditions.

Use Format(template,[arguments]) with zero-based placeholders. Join(list,separator), Split(text,separator), Contains(value,part) and Replace(text,old,new) handle text or selections. Dates use YYYY-MM-DD. AddDays(date,days), DaysBetween(start,end) and FormatDate(date,style) use styles "YMD", "MD" or "YM" for formatting.

```shioji-ui v1
root = Column([date, note])
date = DateInput($start, "2026-12-31", "Start date")
note = Format("Review on {0}", [due])
due = AddDays($start, 2)
```
