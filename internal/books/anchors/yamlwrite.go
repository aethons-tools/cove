package anchors

// yamlwrite.go: a string as the yaml package (2.x), which the book build's
// writer used, writes one in a block mapping, with lineWidth 0 (no
// folding): plain where it reads back as the same string, else quoted, or
// as a literal block where asked.

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

type scalarType int

const (
	scalarPlain scalarType = iota
	scalarLiteral
	scalarDouble
)

var (
	reYAMLControl   = regexp.MustCompile(`[\x00-\x08\x0b-\x1f\x7f-\x{9f}]`)
	rePlainUnsafe   = regexp.MustCompile("^[\n\t ,\\[\\]{}#&*!|>'\"%@`]|^[?-]$|^[?-][ \t]|[\n:][ \t]|[ \t]\n|[\n\t ]#|[\n\t :]$")
	reTrailingSpace = regexp.MustCompile(`\n[\t ]+$`)
	reNewlines      = regexp.MustCompile(`\n+`)
	// The core schema's tags other than str: a plain scalar any of them
	// matches would read back as something else.
	reCoreTags = []*regexp.Regexp{
		regexp.MustCompile(`^(?:~|[Nn]ull|NULL)?$`),
		regexp.MustCompile(`^(?:[Tt]rue|TRUE|[Ff]alse|FALSE)$`),
		regexp.MustCompile(`^0o[0-7]+$`),
		regexp.MustCompile(`^[-+]?[0-9]+$`),
		regexp.MustCompile(`^0x[0-9a-fA-F]+$`),
		regexp.MustCompile(`^(?:[-+]?\.(?:inf|Inf|INF)|\.nan|\.NaN|\.NAN)$`),
		regexp.MustCompile(`^[-+]?(?:\.[0-9]+|[0-9]+(?:\.[0-9]*)?)[eE][-+]?[0-9]+$`),
		regexp.MustCompile(`^[-+]?(?:\.[0-9]+|[0-9]+\.[0-9]*)$`),
	}
)

// yamlScalar returns value written as a scalar of typ, at indent (the
// indentation of its block's lines); key says it is a mapping's key.
func yamlScalar(value, indent string, key bool, typ scalarType) string {
	if typ != scalarDouble && reYAMLControl.MatchString(value) {
		typ = scalarDouble
	}
	switch typ {
	case scalarLiteral:
		if key {
			return yamlQuoted(value, indent, key)
		}
		return yamlBlock(value, indent, key)
	case scalarDouble:
		return yamlDouble(value, indent, key)
	}
	return yamlPlain(value, indent, key)
}

func yamlPlain(value, indent string, key bool) string {
	if key && strings.Contains(value, "\n") {
		return yamlQuoted(value, indent, key)
	}
	if rePlainUnsafe.MatchString(value) {
		if key || !strings.Contains(value, "\n") {
			return yamlQuoted(value, indent, key)
		}
		return yamlBlock(value, indent, key)
	}
	if !key && strings.Contains(value, "\n") {
		return yamlBlock(value, indent, key)
	}
	for _, re := range reCoreTags {
		if re.MatchString(value) {
			return yamlQuoted(value, indent, key)
		}
	}
	return value
}

func yamlQuoted(value, indent string, key bool) string {
	hasDouble := strings.Contains(value, `"`)
	hasSingle := strings.Contains(value, "'")
	if hasDouble && !hasSingle {
		return yamlSingle(value, indent, key)
	}
	return yamlDouble(value, indent, key)
}

var reSpaceAroundNL = regexp.MustCompile(`[ \t]\n|\n[ \t]`)

func yamlSingle(value, indent string, key bool) string {
	if (key && strings.Contains(value, "\n")) || reSpaceAroundNL.MatchString(value) {
		return yamlDouble(value, indent, key)
	}
	v := strings.ReplaceAll(value, "'", "''")
	v = reNewlines.ReplaceAllStringFunc(v, func(m string) string { return m + "\n" + indent })
	return "'" + v + "'"
}

// jsJSON is JSON.stringify of a string.
func jsJSON(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 {
				fmt.Fprintf(&b, `\u%04x`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

// jsLength is a string's length in UTF-16 code units, as JavaScript has it.
func jsLength(s string) int {
	n := 0
	for _, r := range s {
		n += len(utf16.Encode([]rune{r}))
	}
	return n
}

func yamlDouble(value, indent string, key bool) string {
	json := jsJSON(value)
	const minMultiLineLength = 40
	var b strings.Builder
	start := 0
	at := func(i int) byte {
		if i < len(json) {
			return json[i]
		}
		return 0
	}
	for i := 0; i < len(json); i++ {
		ch := json[i]
		if ch == ' ' && at(i+1) == '\\' && at(i+2) == 'n' {
			b.WriteString(json[start:i] + `\ `)
			i++
			start = i
			ch = '\\'
		}
		if ch != '\\' {
			continue
		}
		switch at(i + 1) {
		case 'u':
			b.WriteString(json[start:i])
			code := json[i+2 : i+6]
			switch code {
			case "0000":
				b.WriteString(`\0`)
			case "0007":
				b.WriteString(`\a`)
			case "000b":
				b.WriteString(`\v`)
			case "001b":
				b.WriteString(`\e`)
			case "0085":
				b.WriteString(`\N`)
			case "00a0":
				b.WriteString(`\_`)
			case "2028":
				b.WriteString(`\L`)
			case "2029":
				b.WriteString(`\P`)
			default:
				if strings.HasPrefix(code, "00") {
					b.WriteString(`\x` + code[2:])
				} else {
					b.WriteString(json[i : i+6])
				}
			}
			i += 5
			start = i + 1
		case 'n':
			if key || at(i+2) == '"' || jsLength(json) < minMultiLineLength {
				i++
				continue
			}
			// The yaml package writes a long string's newlines as line
			// breaks, which folding reads back as one.
			b.WriteString(json[start:i] + "\n\n")
			for at(i+2) == '\\' && at(i+3) == 'n' && at(i+4) != '"' {
				b.WriteString("\n")
				i += 2
			}
			b.WriteString(indent)
			if at(i+2) == ' ' {
				b.WriteString(`\`)
			}
			i++
			start = i + 1
		default:
			i++
		}
	}
	if start == 0 {
		return json
	}
	return b.String() + json[start:]
}

// yamlBlock writes value as a literal block scalar.
func yamlBlock(value, indent string, key bool) string {
	if reTrailingSpace.MatchString(value) {
		return yamlQuoted(value, indent, key)
	}
	if value == "" {
		return "|\n"
	}
	endStart := len(value)
	for endStart > 0 && strings.IndexByte("\n\t ", value[endStart-1]) >= 0 {
		endStart--
	}
	end := value[endStart:]
	chomp := ""
	switch nl := strings.IndexByte(end, '\n'); {
	case nl < 0:
		chomp = "-"
	case value == end || nl != len(end)-1:
		chomp = "+"
	}
	if end != "" {
		value = value[:len(value)-len(end)]
		end = strings.TrimSuffix(end, "\n")
		end = blockEndNewlines(end, indent)
	}
	startWithSpace := false
	startEnd := 0
	startNL := -1
	for ; startEnd < len(value); startEnd++ {
		ch := value[startEnd]
		if ch == ' ' {
			startWithSpace = true
		} else if ch == '\n' {
			startNL = startEnd
		} else {
			break
		}
	}
	cut := startEnd
	if startNL < startEnd {
		cut = startNL + 1
	}
	start := value[:cut]
	if start != "" {
		value = value[len(start):]
		start = reNewlines.ReplaceAllStringFunc(start, func(m string) string { return m + indent })
	}
	header := chomp
	if startWithSpace {
		header = "2" + chomp
		if indent == "" {
			header = "1" + chomp
		}
	}
	value = reNewlines.ReplaceAllStringFunc(value, func(m string) string { return m + indent })
	return "|" + header + "\n" + indent + start + value + end
}

// blockEndNewlines indents the runs of newlines in a block's trailing
// whitespace that aren't at its end, as the yaml package's
// /(^|(?<!\n))\n+(?!\n|$)/g does.
func blockEndNewlines(end, indent string) string {
	var b strings.Builder
	for i := 0; i < len(end); {
		if end[i] != '\n' {
			_, n := utf8.DecodeRuneInString(end[i:])
			b.WriteString(end[i : i+n])
			i += n
			continue
		}
		j := i
		for j < len(end) && end[j] == '\n' {
			j++
		}
		b.WriteString(end[i:j])
		if j < len(end) {
			b.WriteString(indent)
		}
		i = j
	}
	return b.String()
}
