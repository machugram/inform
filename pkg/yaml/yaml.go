// Package yaml implements a fast, zero-dependency YAML subset parser and
// struct unmarshaler tailored for flat inform configuration manifests.
package yaml

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

type line struct {
	num    int
	indent int
	raw    string
	text   string
}

// Parse parses YAML bytes into generic Go values (map[string]any, []any, scalars).
func Parse(data []byte) (any, error) {
	lines := tokenize(string(data))
	if len(lines) == 0 {
		return map[string]any{}, nil
	}
	val, next, err := parseNode(lines, 0, lines[0].indent)
	if err != nil {
		return nil, err
	}
	if next < len(lines) {
		return nil, fmt.Errorf("yaml line %d: unexpected trailing content %q", lines[next].num, lines[next].text)
	}
	return val, nil
}

// Unmarshal parses YAML bytes and decodes them into dst using JSON struct tags.
func Unmarshal(data []byte, dst any) error {
	v, err := Parse(data)
	if err != nil {
		return err
	}
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("yaml marshal intermediate: %w", err)
	}
	if err := json.Unmarshal(b, dst); err != nil {
		return fmt.Errorf("yaml decode struct: %w", err)
	}
	return nil
}

func tokenize(src string) []line {
	rawLines := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
	out := make([]line, 0, len(rawLines))
	for i, r := range rawLines {
		indent := 0
		for indent < len(r) && r[indent] == ' ' {
			indent++
		}
		trimmed := strings.TrimSpace(r)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || trimmed == "---" {
			continue
		}
		cleaned := strings.TrimSpace(stripInlineComment(r[indent:]))
		if cleaned == "" {
			continue
		}
		out = append(out, line{
			num:    i + 1,
			indent: indent,
			raw:    r,
			text:   cleaned,
		})
	}
	return out
}

func stripInlineComment(s string) string {
	var inSingle, inDouble bool
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\\' && inDouble {
			i++
			continue
		}
		if c == '\'' && !inDouble {
			inSingle = !inSingle
			continue
		}
		if c == '"' && !inSingle {
			inDouble = !inDouble
			continue
		}
		if c == '#' && !inSingle && !inDouble {
			if i == 0 || s[i-1] == ' ' || s[i-1] == '\t' {
				return s[:i]
			}
		}
	}
	return s
}

func isSeqItem(t string) bool {
	return t == "-" || strings.HasPrefix(t, "- ")
}

func parseNode(lines []line, idx, minIndent int) (any, int, error) {
	if idx >= len(lines) {
		return nil, idx, nil
	}
	if isSeqItem(lines[idx].text) {
		return parseSeq(lines, idx, lines[idx].indent)
	}
	return parseMap(lines, idx, lines[idx].indent)
}

func parseSeq(lines []line, idx, seqIndent int) ([]any, int, error) {
	var out []any
	for idx < len(lines) {
		ln := lines[idx]
		if ln.indent < seqIndent || (ln.indent == seqIndent && !isSeqItem(ln.text)) {
			break
		}
		if ln.indent != seqIndent {
			return nil, idx, fmt.Errorf("yaml line %d: unexpected indent %d in sequence (expected %d)", ln.num, ln.indent, seqIndent)
		}
		rest := strings.TrimSpace(strings.TrimPrefix(ln.text, "-"))
		if rest == "" {
			if idx+1 < len(lines) && lines[idx+1].indent > seqIndent {
				item, next, err := parseNode(lines, idx+1, lines[idx+1].indent)
				if err != nil {
					return nil, next, err
				}
				out = append(out, item)
				idx = next
				continue
			}
			out = append(out, nil)
			idx++
			continue
		}
		if key, valStr, ok := splitKeyVal(rest); ok {
			// Map item starting on the `- ` line
			m := map[string]any{}
			itemIndent := ln.indent + 2
			v, next, err := parseKeyVal(lines, idx, itemIndent, key, valStr)
			if err != nil {
				return nil, next, err
			}
			m[key] = v
			idx = next
			if idx < len(lines) && lines[idx].indent >= itemIndent && !isSeqItem(lines[idx].text) {
				subMap, next2, err := parseMap(lines, idx, lines[idx].indent)
				if err != nil {
					return nil, next2, err
				}
				for k, sv := range subMap {
					m[k] = sv
				}
				idx = next2
			}
			out = append(out, m)
			continue
		}
		v, err := parseScalar(rest)
		if err != nil {
			return nil, idx, fmt.Errorf("yaml line %d: %w", ln.num, err)
		}
		out = append(out, v)
		idx++
	}
	return out, idx, nil
}

func parseMap(lines []line, idx, mapIndent int) (map[string]any, int, error) {
	out := make(map[string]any)
	for idx < len(lines) {
		ln := lines[idx]
		if ln.indent < mapIndent {
			break
		}
		if isSeqItem(ln.text) {
			break
		}
		if ln.indent > mapIndent {
			return nil, idx, fmt.Errorf("yaml line %d: unexpected indentation %d (expected %d)", ln.num, ln.indent, mapIndent)
		}
		key, valStr, ok := splitKeyVal(ln.text)
		if !ok {
			return nil, idx, fmt.Errorf("yaml line %d: expected key: value, got %q", ln.num, ln.text)
		}
		v, next, err := parseKeyVal(lines, idx, mapIndent, key, valStr)
		if err != nil {
			return nil, next, err
		}
		out[key] = v
		idx = next
	}
	return out, idx, nil
}

func parseKeyVal(lines []line, idx, parentIndent int, _ string, valStr string) (any, int, error) {
	if valStr == "|" || valStr == "|-" {
		return parseBlockScalar(lines, idx+1, parentIndent, valStr == "|-")
	}
	if valStr == "" {
		if idx+1 < len(lines) && (lines[idx+1].indent > parentIndent || (lines[idx+1].indent == parentIndent && isSeqItem(lines[idx+1].text))) {
			return parseNode(lines, idx+1, lines[idx+1].indent)
		}
		return map[string]any{}, idx + 1, nil
	}
	v, err := parseScalar(valStr)
	if err != nil {
		return nil, idx, fmt.Errorf("yaml line %d: %w", lines[idx].num, err)
	}
	return v, idx + 1, nil
}

func parseBlockScalar(lines []line, idx, parentIndent int, stripTrailing bool) (string, int, error) {
	if idx >= len(lines) || lines[idx].indent <= parentIndent {
		return "", idx, nil
	}
	blockIndent := lines[idx].indent
	var b strings.Builder
	for idx < len(lines) {
		ln := lines[idx]
		if ln.indent < blockIndent {
			break
		}
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		if len(ln.raw) >= blockIndent {
			b.WriteString(strings.TrimRight(ln.raw[blockIndent:], " \t"))
		}
		idx++
	}
	if !stripTrailing {
		b.WriteByte('\n')
	}
	return b.String(), idx, nil
}

func splitKeyVal(s string) (string, string, bool) {
	var inSingle, inDouble bool
	depth := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\'' && !inDouble {
			inSingle = !inSingle
			continue
		}
		if c == '"' && !inSingle {
			inDouble = !inDouble
			continue
		}
		if inSingle || inDouble {
			continue
		}
		switch c {
		case '[', '{':
			depth++
		case ']', '}':
			depth--
		case ':':
			if depth == 0 && (i+1 == len(s) || s[i+1] == ' ' || s[i+1] == '\t') {
				key := unquote(strings.TrimSpace(s[:i]))
				val := strings.TrimSpace(s[i+1:])
				return key, val, true
			}
		}
	}
	return "", "", false
}

func unquote(s string) string {
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		return s[1 : len(s)-1]
	}
	return s
}

func parseScalar(s string) (any, error) {
	if s == "" {
		return "", nil
	}
	if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		return parseFlowList(s[1 : len(s)-1])
	}
	if strings.HasPrefix(s, "{") && strings.HasSuffix(s, "}") {
		return parseFlowMap(s[1 : len(s)-1])
	}
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		u, err := strconv.Unquote(s)
		if err != nil {
			return s[1 : len(s)-1], nil
		}
		return u, nil
	}
	if len(s) >= 2 && s[0] == '\'' && s[len(s)-1] == '\'' {
		return strings.ReplaceAll(s[1:len(s)-1], "''", "'"), nil
	}
	switch s {
	case "null", "~":
		return nil, nil
	case "true":
		return true, nil
	case "false":
		return false, nil
	}
	if i, err := strconv.ParseInt(s, 10, 64); err == nil {
		return i, nil
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		return f, nil
	}
	return s, nil
}

func parseFlowList(inner string) ([]any, error) {
	inner = strings.TrimSpace(inner)
	if inner == "" {
		return []any{}, nil
	}
	parts := splitFlow(inner)
	out := make([]any, 0, len(parts))
	for _, p := range parts {
		v, err := parseScalar(strings.TrimSpace(p))
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

func parseFlowMap(inner string) (map[string]any, error) {
	inner = strings.TrimSpace(inner)
	out := make(map[string]any)
	if inner == "" {
		return out, nil
	}
	for _, p := range splitFlow(inner) {
		k, vStr, ok := splitKeyVal(strings.TrimSpace(p))
		if !ok {
			return nil, fmt.Errorf("invalid flow map entry %q", p)
		}
		v, err := parseScalar(vStr)
		if err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, nil
}

func splitFlow(s string) []string {
	var parts []string
	var inSingle, inDouble bool
	depth := 0
	start := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\\' && inDouble {
			i++
			continue
		}
		if c == '\'' && !inDouble {
			inSingle = !inSingle
		} else if c == '"' && !inSingle {
			inDouble = !inDouble
		} else if !inSingle && !inDouble {
			switch c {
			case '[', '{':
				depth++
			case ']', '}':
				depth--
			case ',':
				if depth == 0 {
					parts = append(parts, s[start:i])
					start = i + 1
				}
			}
		}
	}
	parts = append(parts, s[start:])
	return parts
}
