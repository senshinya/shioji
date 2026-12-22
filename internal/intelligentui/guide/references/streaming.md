# Progressive output

1. Give the conclusion and state assumptions. Use an exact top-level shioji-ui v1 fence.
2. Start with root = Column([...]) in final reading order. Declare grid slots, headings, controls and result nodes early. Put large tables after primary controls when possible.
3. Write each declaration on its own complete line. Use forward references. Append formulas, then Data and Record rows, Point samples or Item rows in order. Declare accurate totals. Never pad the display with fake zeros or placeholder data.
4. Do not re-declare IDs or reorder earlier output. Close the fence only when all references resolve. Leave user actions to the reader.
5. If a previous block failed, address its diagnostic when relevant. Do not resend it or repeat a user action automatically.
