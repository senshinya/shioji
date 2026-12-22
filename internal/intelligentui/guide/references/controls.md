# Controls

Use one owner for each $state. Bind it to a result or a confirmed action. Form([ids]) groups state owners only. Slider and NumberInput take ($state,min,max,default,label) with integer bounds. NumberField($state,label) mirrors an existing slider or numeric input. TextInput($state,label,maxLength,required) allows 1–512 characters. Never ask for secrets.

Select and Radio take ($state,choices,default,label). MultiSelect uses an array of defaults. SegmentedControl($state,choices,default) accepts 2–4 choices. Toggle($state,defaultBool,label) and DateInput($state,"YYYY-MM-DD",label) supply boolean and date inputs.

```shioji-ui v1
root = Column([fields, result])
fields = Form([attempts, delay])
attempts = NumberInput($tries, 1, 5, 3, "Retries")
delay = NumberInput($wait, 1, 60, 10, "Interval in seconds")
result = Stat("Total wait", duration, "s")
duration = Multiply($tries, $wait)
```
