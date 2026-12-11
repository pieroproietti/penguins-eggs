package chef

import (
	"fmt"
	"strconv"
	"strings"
)

type yamlKind int

const (
	yamlNull yamlKind = iota
	yamlScalar
	yamlMap
	yamlSeq
)

type yamlEntry struct {
	key string
	val *yamlNode
}

type yamlNode struct {
	kind    yamlKind
	scalar  string
	entries []yamlEntry
	items   []*yamlNode
	line    int
}

func (n *yamlNode) mapGet(key string) (*yamlNode, bool) {
	if n == nil || n.kind != yamlMap {
		return nil, false
	}
	for _, e := range n.entries {
		if e.key == key {
			return e.val, true
		}
	}
	return nil, false
}

func (n *yamlNode) asString() (string, error) {
	if n == nil || n.kind == yamlNull {
		return "", nil
	}
	if n.kind != yamlScalar {
		return "", fmt.Errorf("riga %d: atteso valore scalare", n.line)
	}
	return n.scalar, nil
}

func (n *yamlNode) asStringSlice() ([]string, error) {
	if n == nil || n.kind == yamlNull {
		return nil, nil
	}
	if n.kind == yamlScalar {
		s := strings.TrimSpace(n.scalar)
		if s == "" {
			return nil, nil
		}
		return []string{s}, nil
	}
	if n.kind != yamlSeq {
		return nil, fmt.Errorf("riga %d: attesa lista YAML", n.line)
	}
	out := make([]string, 0, len(n.items))
	for _, it := range n.items {
		if it.kind == yamlNull {
			continue
		}
		if it.kind != yamlScalar {
			return nil, fmt.Errorf("riga %d: atteso elemento stringa nella lista", it.line)
		}
		if s := strings.TrimSpace(it.scalar); s != "" {
			out = append(out, s)
		}
	}
	return out, nil
}

type yamlLine struct {
	parsed bool
	num    int
	raw    string
	indent int
	text   string
	blank  bool
}

func parseYAMLDocument(raw string) (*yamlNode, error) {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	rawLines := strings.Split(raw, "\n")
	lines := make([]yamlLine, len(rawLines))
	for i, rl := range rawLines {
		lines[i] = yamlLine{
			num: i + 1,
			raw: rl,
		}
	}

	p := &yamlParser{lines: lines, pos: 0}
	if err := p.skipBlanksAndDocStart(); err != nil {
		return nil, err
	}
	if p.eof() {
		return &yamlNode{kind: yamlMap, line: 1}, nil
	}
	ln, err := p.peek()
	if err != nil {
		return nil, err
	}
	if ln.text == "..." {
		return &yamlNode{kind: yamlMap, line: ln.num}, nil
	}

	node, err := p.parseBlock(ln.indent)
	if err != nil {
		return nil, err
	}
	if err := p.skipBlanks(); err != nil {
		return nil, err
	}
	if !p.eof() {
		ln, err = p.peek()
		if err != nil {
			return nil, err
		}
		if ln.text == "..." {
			p.pos++
			if err := p.skipBlanks(); err != nil {
				return nil, err
			}
		}
	}
	if !p.eof() {
		ln, err = p.peek()
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("YAML riga %d: contenuto inatteso o indentazione incoerente: %q", ln.num, ln.text)
	}
	return node, nil
}

type yamlParser struct {
	lines []yamlLine
	pos   int
}

func (p *yamlParser) eof() bool {
	return p.pos >= len(p.lines)
}

func (p *yamlParser) peek() (yamlLine, error) {
	ln := &p.lines[p.pos]
	if ln.parsed {
		return *ln, nil
	}
	if hasLeadingTab(ln.raw) {
		return yamlLine{}, fmt.Errorf("YAML riga %d: indentazione con tabulazioni non consentita", ln.num)
	}
	noComment, err := stripCommentCheckingQuotes(ln.raw)
	if err != nil {
		return yamlLine{}, fmt.Errorf("YAML riga %d: %w", ln.num, err)
	}
	trimmed := strings.TrimSpace(noComment)
	ln.indent = leadingSpaces(ln.raw)
	ln.text = trimmed
	ln.blank = trimmed == ""
	ln.parsed = true
	return *ln, nil
}

func (p *yamlParser) skipBlanks() error {
	for !p.eof() {
		// Righe completamente vuote o commenti puri senza virgolette
		rawTrim := strings.TrimSpace(p.lines[p.pos].raw)
		if rawTrim == "" || strings.HasPrefix(rawTrim, "#") {
			p.pos++
			continue
		}
		ln, err := p.peek()
		if err != nil {
			return err
		}
		if !ln.blank {
			break
		}
		p.pos++
	}
	return nil
}

func (p *yamlParser) skipBlanksAndDocStart() error {
	for {
		if err := p.skipBlanks(); err != nil {
			return err
		}
		if p.eof() {
			return nil
		}
		ln, err := p.peek()
		if err != nil {
			return err
		}
		if ln.text == "---" {
			p.pos++
			continue
		}
		return nil
	}
}

func (p *yamlParser) parseBlock(expectedIndent int) (*yamlNode, error) {
	if err := p.skipBlanks(); err != nil {
		return nil, err
	}
	if p.eof() {
		return &yamlNode{kind: yamlNull}, nil
	}
	ln, err := p.peek()
	if err != nil {
		return nil, err
	}
	if ln.text == "..." || ln.text == "---" || ln.indent < expectedIndent {
		return &yamlNode{kind: yamlNull, line: ln.num}, nil
	}
	if isSequenceLine(ln.text) {
		return p.parseSeq(ln.indent)
	}
	if _, _, ok := splitYAMLKeyValue(ln.text); ok {
		return p.parseMap(ln.indent)
	}
	p.pos++
	return parseInlineValue(ln.text, ln.num)
}

func (p *yamlParser) parseSeq(seqIndent int) (*yamlNode, error) {
	firstLn, err := p.peek()
	if err != nil {
		return nil, err
	}
	seq := &yamlNode{kind: yamlSeq, line: firstLn.num}
	for {
		if err := p.skipBlanks(); err != nil {
			return nil, err
		}
		if p.eof() {
			break
		}
		ln, err := p.peek()
		if err != nil {
			return nil, err
		}
		if ln.text == "..." || ln.text == "---" || ln.indent < seqIndent {
			break
		}
		if ln.indent > seqIndent {
			return nil, fmt.Errorf("YAML riga %d: indentazione non valida nella lista (atteso %d, trovato %d)", ln.num, seqIndent, ln.indent)
		}
		if !isSequenceLine(ln.text) {
			break
		}

		afterDashRaw := strings.TrimSpace(ln.text[1:])
		if afterDashRaw == "" {
			p.pos++
			if err := p.skipBlanks(); err != nil {
				return nil, err
			}
			if p.eof() {
				seq.items = append(seq.items, &yamlNode{kind: yamlNull, line: ln.num})
				continue
			}
			nextLn, err := p.peek()
			if err != nil {
				return nil, err
			}
			if nextLn.indent <= seqIndent {
				seq.items = append(seq.items, &yamlNode{kind: yamlNull, line: ln.num})
				continue
			}
			child, err := p.parseBlock(nextLn.indent)
			if err != nil {
				return nil, err
			}
			seq.items = append(seq.items, child)
			continue
		}

		rawAfterIndent := ln.raw[ln.indent+1:]
		extraSpaces := leadingSpaces(rawAfterIndent)
		itemIndent := ln.indent + 1 + extraSpaces

		if k, v, ok := splitYAMLKeyValue(afterDashRaw); ok {
			p.pos++
			itemMap, err := p.parseInlineStartedMap(itemIndent, k, v, ln.num)
			if err != nil {
				return nil, err
			}
			seq.items = append(seq.items, itemMap)
			continue
		}

		p.pos++
		valNode, err := parseInlineValue(afterDashRaw, ln.num)
		if err != nil {
			return nil, err
		}
		seq.items = append(seq.items, valNode)
	}
	return seq, nil
}

func (p *yamlParser) parseMap(mapIndent int) (*yamlNode, error) {
	ln, err := p.peek()
	if err != nil {
		return nil, err
	}
	m := &yamlNode{kind: yamlMap, line: ln.num}
	return p.continueMap(m, mapIndent)
}

func (p *yamlParser) parseInlineStartedMap(mapIndent int, firstKey, firstVal string, lineNum int) (*yamlNode, error) {
	m := &yamlNode{kind: yamlMap, line: lineNum}
	valNode, err := p.resolveMapValue(mapIndent, firstVal, lineNum)
	if err != nil {
		return nil, err
	}
	m.entries = append(m.entries, yamlEntry{key: unquoteYAMLString(firstKey), val: valNode})
	return p.continueMap(m, mapIndent)
}

func (p *yamlParser) continueMap(m *yamlNode, mapIndent int) (*yamlNode, error) {
	for {
		if err := p.skipBlanks(); err != nil {
			return nil, err
		}
		if p.eof() {
			break
		}
		ln, err := p.peek()
		if err != nil {
			return nil, err
		}
		if ln.text == "..." || ln.text == "---" || ln.indent < mapIndent {
			break
		}
		if ln.indent > mapIndent {
			return nil, fmt.Errorf("YAML riga %d: indentazione mappa non allineata (atteso %d, trovato %d)", ln.num, mapIndent, ln.indent)
		}
		if isSequenceLine(ln.text) {
			break
		}
		k, v, ok := splitYAMLKeyValue(ln.text)
		if !ok {
			return nil, fmt.Errorf("YAML riga %d: attesa coppia 'chiave: valore', trovato %q", ln.num, ln.text)
		}
		p.pos++
		valNode, err := p.resolveMapValue(mapIndent, v, ln.num)
		if err != nil {
			return nil, err
		}
		m.entries = append(m.entries, yamlEntry{key: unquoteYAMLString(k), val: valNode})
	}
	return m, nil
}

func (p *yamlParser) resolveMapValue(parentIndent int, rawVal string, lineNum int) (*yamlNode, error) {
	trimmed := strings.TrimSpace(rawVal)
	if isBlockScalarHeader(trimmed) {
		text, err := p.readBlockScalar(parentIndent, trimmed)
		if err != nil {
			return nil, err
		}
		return &yamlNode{kind: yamlScalar, scalar: text, line: lineNum}, nil
	}
	if trimmed != "" {
		return parseInlineValue(trimmed, lineNum)
	}

	if err := p.skipBlanks(); err != nil {
		return nil, err
	}
	if p.eof() {
		return &yamlNode{kind: yamlNull, line: lineNum}, nil
	}
	next, err := p.peek()
	if err != nil {
		return nil, err
	}
	if next.text == "..." || next.text == "---" || next.indent < parentIndent {
		return &yamlNode{kind: yamlNull, line: lineNum}, nil
	}
	if next.indent == parentIndent {
		if isSequenceLine(next.text) {
			return p.parseSeq(next.indent)
		}
		return &yamlNode{kind: yamlNull, line: lineNum}, nil
	}
	return p.parseBlock(next.indent)
}

func isBlockScalarHeader(s string) bool {
	if s == "" || (s[0] != '|' && s[0] != '>') {
		return false
	}
	rest := strings.TrimSpace(s[1:])
	if rest == "" || rest == "-" || rest == "+" {
		return true
	}
	for _, r := range rest {
		if r != '-' && r != '+' && (r < '1' || r > '9') {
			return false
		}
	}
	return len(rest) <= 2
}

func (p *yamlParser) readBlockScalar(parentIndent int, header string) (string, error) {
	folded := header[0] == '>'
	chomp := "clip"
	if strings.Contains(header, "-") {
		chomp = "strip"
	} else if strings.Contains(header, "+") {
		chomp = "keep"
	}

	blockIndent := -1
	var rawBlockLines []string

	for !p.eof() {
		rawLine := p.lines[p.pos].raw
		if strings.TrimSpace(rawLine) == "" {
			rawBlockLines = append(rawBlockLines, "")
			p.pos++
			continue
		}
		ind := leadingSpaces(rawLine)
		if ind <= parentIndent {
			break
		}
		if blockIndent < 0 {
			blockIndent = ind
		}
		if ind < blockIndent {
			break
		}
		rawBlockLines = append(rawBlockLines, rawLine[blockIndent:])
		p.pos++
	}

	trailingEmpty := 0
	for len(rawBlockLines) > 0 && rawBlockLines[len(rawBlockLines)-1] == "" {
		rawBlockLines = rawBlockLines[:len(rawBlockLines)-1]
		trailingEmpty++
	}

	if len(rawBlockLines) == 0 {
		if chomp == "keep" && trailingEmpty > 0 {
			return strings.Repeat("\n", trailingEmpty), nil
		}
		return "", nil
	}

	var body string
	if !folded {
		body = strings.Join(rawBlockLines, "\n")
	} else {
		var b strings.Builder
		for i, l := range rawBlockLines {
			if i > 0 {
				if l == "" || rawBlockLines[i-1] == "" || strings.HasPrefix(l, " ") || strings.HasPrefix(rawBlockLines[i-1], " ") {
					b.WriteByte('\n')
				} else {
					b.WriteByte(' ')
				}
			}
			b.WriteString(l)
		}
		body = b.String()
	}

	switch chomp {
	case "strip":
		return body, nil
	case "keep":
		return body + "\n" + strings.Repeat("\n", trailingEmpty), nil
	default:
		return body + "\n", nil
	}
}

func parseInlineValue(s string, lineNum int) (*yamlNode, error) {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" || trimmed == "~" || trimmed == "null" || trimmed == "Null" || trimmed == "NULL" {
		return &yamlNode{kind: yamlNull, line: lineNum}, nil
	}
	if trimmed == "{}" {
		return &yamlNode{kind: yamlMap, line: lineNum}, nil
	}
	if trimmed == "[]" {
		return &yamlNode{kind: yamlSeq, line: lineNum}, nil
	}
	if strings.HasPrefix(trimmed, "[") {
		if !strings.HasSuffix(trimmed, "]") {
			return nil, fmt.Errorf("YAML riga %d: parentesi quadra '[' non chiusa", lineNum)
		}
		inner := strings.TrimSpace(trimmed[1 : len(trimmed)-1])
		seq := &yamlNode{kind: yamlSeq, line: lineNum}
		if inner == "" {
			return seq, nil
		}
		parts, err := splitInlineCSV(inner)
		if err != nil {
			return nil, fmt.Errorf("YAML riga %d: %w", lineNum, err)
		}
		for _, part := range parts {
			itemNode, err := parseInlineValue(part, lineNum)
			if err != nil {
				return nil, err
			}
			seq.items = append(seq.items, itemNode)
		}
		return seq, nil
	}
	if strings.HasPrefix(trimmed, "{") {
		if !strings.HasSuffix(trimmed, "}") {
			return nil, fmt.Errorf("YAML riga %d: parentesi graffa '{' non chiusa", lineNum)
		}
		inner := strings.TrimSpace(trimmed[1 : len(trimmed)-1])
		m := &yamlNode{kind: yamlMap, line: lineNum}
		if inner == "" {
			return m, nil
		}
		parts, err := splitInlineCSV(inner)
		if err != nil {
			return nil, fmt.Errorf("YAML riga %d: %w", lineNum, err)
		}
		for _, part := range parts {
			k, v, ok := splitYAMLKeyValue(strings.TrimSpace(part))
			if !ok {
				return nil, fmt.Errorf("YAML riga %d: mappa inline non valida %q", lineNum, part)
			}
			valNode, err := parseInlineValue(v, lineNum)
			if err != nil {
				return nil, err
			}
			m.entries = append(m.entries, yamlEntry{key: unquoteYAMLString(k), val: valNode})
		}
		return m, nil
	}
	return &yamlNode{
		kind:   yamlScalar,
		scalar: unquoteYAMLString(trimmed),
		line:   lineNum,
	}, nil
}

func splitInlineCSV(s string) ([]string, error) {
	var parts []string
	inSingle := false
	inDouble := false
	depthBracket := 0
	depthBrace := 0
	start := 0

	for i := 0; i < len(s); i++ {
		ch := s[i]
		switch ch {
		case '\'':
			if !inDouble {
				if inSingle && i+1 < len(s) && s[i+1] == '\'' {
					i++
					continue
				}
				inSingle = !inSingle
			}
		case '"':
			if !inSingle && !isEscapedQuote(s, i) {
				inDouble = !inDouble
			}
		case '[':
			if !inSingle && !inDouble {
				depthBracket++
			}
		case ']':
			if !inSingle && !inDouble {
				depthBracket--
			}
		case '{':
			if !inSingle && !inDouble {
				depthBrace++
			}
		case '}':
			if !inSingle && !inDouble {
				depthBrace--
			}
		case ',':
			if !inSingle && !inDouble && depthBracket == 0 && depthBrace == 0 {
				parts = append(parts, strings.TrimSpace(s[start:i]))
				start = i + 1
			}
		}
	}
	if inSingle || inDouble {
		return nil, fmt.Errorf("virgolette non chiuse")
	}
	if depthBracket != 0 || depthBrace != 0 {
		return nil, fmt.Errorf("parentesi non bilanciate")
	}
	parts = append(parts, strings.TrimSpace(s[start:]))
	return parts, nil
}

func isSequenceLine(trimmed string) bool {
	if trimmed == "-" {
		return true
	}
	return len(trimmed) >= 2 && trimmed[0] == '-' && (trimmed[1] == ' ' || trimmed[1] == '\t')
}

func splitYAMLKeyValue(s string) (string, string, bool) {
	inSingle := false
	inDouble := false
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\'':
			if !inDouble {
				if inSingle && i+1 < len(s) && s[i+1] == '\'' {
					i++
					continue
				}
				inSingle = !inSingle
			}
		case '"':
			if !inSingle && !isEscapedQuote(s, i) {
				inDouble = !inDouble
			}
		case ':':
			if !inSingle && !inDouble {
				if i+1 == len(s) || s[i+1] == ' ' || s[i+1] == '\t' {
					key := strings.TrimSpace(s[:i])
					if key == "" {
						return "", "", false
					}
					val := ""
					if i+1 < len(s) {
						val = strings.TrimSpace(s[i+1:])
					}
					return key, val, true
				}
			}
		}
	}
	return "", "", false
}

func stripCommentCheckingQuotes(line string) (string, error) {
	inSingle := false
	inDouble := false
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case '\'':
			if !inDouble {
				if inSingle && i+1 < len(line) && line[i+1] == '\'' {
					i++
					continue
				}
				inSingle = !inSingle
			}
		case '"':
			if !inSingle && !isEscapedQuote(line, i) {
				inDouble = !inDouble
			}
		case '#':
			if !inSingle && !inDouble {
				if i == 0 || line[i-1] == ' ' || line[i-1] == '\t' {
					return line[:i], nil
				}
			}
		}
	}
	if inSingle || inDouble {
		return "", fmt.Errorf("stringa tra virgolette non chiusa")
	}
	return line, nil
}

func isEscapedQuote(s string, idx int) bool {
	backslashes := 0
	for j := idx - 1; j >= 0 && s[j] == '\\'; j-- {
		backslashes++
	}
	return backslashes%2 == 1
}

func unquoteYAMLString(s string) string {
	if len(s) >= 2 {
		if s[0] == '"' && s[len(s)-1] == '"' {
			if unq, err := strconv.Unquote(s); err == nil {
				return unq
			}
			return s[1 : len(s)-1]
		}
		if s[0] == '\'' && s[len(s)-1] == '\'' {
			return strings.ReplaceAll(s[1:len(s)-1], "''", "'")
		}
	}
	return s
}

func leadingSpaces(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] == ' ' {
			n++
		} else {
			break
		}
	}
	return n
}

func hasLeadingTab(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == ' ' {
			continue
		}
		return s[i] == '\t'
	}
	return false
}
