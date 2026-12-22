package intelligentui

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"
)

const MaxDataBytes = 256 << 10

// DecodeTable accepts rectangular records only. No expressions, formula
// expansion, filesystem access or model-provided source identifiers.
func DecodeTable(data []byte, csvInput bool) (Table, error) {
	var t Table
	if len(data) > MaxDataBytes || !utf8.Valid(data) {
		return t, invalid
	}
	if csvInput {
		reader := csv.NewReader(bytes.NewReader(data))
		cols, err := reader.Read()
		if err != nil || len(cols) > 16 {
			return t, invalid
		}
		t.Columns = cols
		for i, c := range cols {
			if !safe(c) || len(c) > 128 {
				return t, invalid
			}
			for _, prev := range cols[:i] {
				if prev == c {
					return t, invalid
				}
			}
		}
		for {
			rec, e := reader.Read()
			if e != nil {
				if e == io.EOF {
					break
				}
				return Table{}, invalid
			}
			if len(t.Rows) >= MaxRows {
				return Table{}, invalid
			}
			r := Row{}
			for i, x := range rec {
				if !safe(x) || len(x) > 2048 {
					return Table{}, invalid
				}
				v := Text(x)
				if x == "true" || x == "false" {
					v = Bool(x == "true")
				} else if numberPattern.MatchString(x) {
					if num, err := strconv.ParseFloat(x, 64); err == nil {
						v = Number(num)
					}
				}
				r[cols[i]] = v
			}
			t.Rows = append(t.Rows, r)
		}
	} else {
		dec := json.NewDecoder(bytes.NewReader(data))
		token, err := dec.Token()
		if err != nil || token != json.Delim('[') {
			return t, invalid
		}
		for dec.More() {
			tok, e := dec.Token()
			if e != nil || tok != json.Delim('{') || len(t.Rows) >= MaxRows {
				return Table{}, invalid
			}
			row := Row{}
			for dec.More() {
				k, e := dec.Token()
				key, ok := k.(string)
				if e != nil || !ok || !safe(key) || len(key) > 128 || row[key].OK() || len(row) >= 16 {
					return Table{}, invalid
				}
				val, e := dec.Token()
				if e != nil {
					return Table{}, invalid
				}
				switch x := val.(type) {
				case string:
					if !safe(x) || len(x) > 2048 {
						return Table{}, invalid
					}
					row[key] = Text(x)
				case bool:
					row[key] = Bool(x)
				case float64:
					row[key] = Number(x)
				default:
					return Table{}, invalid
				}
				if !row[key].OK() {
					return Table{}, invalid
				}
				if len(t.Rows) == 0 {
					t.Columns = append(t.Columns, key)
				}
			}
			if _, err = dec.Token(); err != nil || len(row) != len(t.Columns) {
				return Table{}, invalid
			}
			t.Rows = append(t.Rows, row)
		}
		if _, err = dec.Token(); err != nil || strings.TrimSpace(string(data[dec.InputOffset():])) != "" {
			return Table{}, invalid
		}
	}
	if len(t.Columns) == 0 || len(t.Rows) == 0 {
		return Table{}, invalid
	}
	for _, r := range t.Rows {
		for _, k := range t.Columns {
			if !r[k].OK() || r[k].Kind != t.Rows[0][k].Kind {
				return Table{}, invalid
			}
		}
	}
	return t, nil
}
