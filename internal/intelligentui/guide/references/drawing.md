# Flows and drawings

Use Flow([textIDs],[[fromID,toID],...]) for short processes. Keep arrows explicit and labels brief. Use Drawing(width,height,[shapeIDs],description) for spatial relationships. Each dimension is 1–2048. Give a readable description and keep coordinates inside the canvas. Use Circle(x,y,radius), Line(x1,y1,x2,y2), Rect(x,y,width,height) and Label(x,y,text). No HTML, SVG or external assets.

```shioji-ui v1
root = Column([flow])
flow = Flow([a,b,c], [[a,b],[b,c]])
a = Text("Compile")
b = Text("Test")
c = Text("Package")
```

```shioji-ui v1
root = Column([plan])
plan = Drawing(320,100,[axis,point,caption], "Sample on a horizontal axis")
axis = Line(20,60,300,60)
point = Circle(145,60,5)
caption = Label(120,28,"Sample")
```
