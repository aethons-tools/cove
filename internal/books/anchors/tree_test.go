package anchors

import (
	"fmt"
	"sort"
	"strings"
)

var kindNames = map[kind]string{
	kindParagraph: "paragraph", kindHeading: "heading", kindCode: "code", kindHTML: "html",
	kindThematicBreak: "thematicBreak", kindBlockquote: "blockquote", kindList: "list", kindItem: "listItem",
	kindTable: "table", kindDefList: "defList", kindDescription: "defListDescription",
	kindContainerDirective: "containerDirective", kindLeafDirective: "leafDirective",
	kindTextDirective: "textDirective", kindYAML: "yaml",
}

// dumpTree writes a page's tree in the format of testdata/markdown/*.tree, which has
// no definitions.
func dumpTree(root *node) string {
	var b strings.Builder
	var dump func(n *node, depth int)
	dump = func(n *node, depth int) {
		for _, c := range n.children {
			if c.kind == kindDefinition {
				continue
			}
			d := depth
			term := c.kind == kindParagraph && n.kind == kindDefList
			if !term {
				fmt.Fprintf(&b, "%s%s %d-%d", strings.Repeat("  ", depth), kindNames[c.kind], c.start, c.end)
				switch c.kind {
				case kindContainerDirective, kindLeafDirective, kindTextDirective:
					var attrs []string
					for k, v := range c.attrs {
						attrs = append(attrs, fmt.Sprintf("%s=%s", k, jsonString(v)))
					}
					sort.Strings(attrs)
					fmt.Fprintf(&b, " %s {%s}", c.name, strings.Join(attrs, " "))
					if c.label != nil && c.label.end > c.label.start {
						fmt.Fprintf(&b, " label=%d-%d", c.label.start, c.label.end)
					}
				}
				if c.isLabel {
					b.WriteString(" LABEL")
				}
				b.WriteByte('\n')
				d++
			}
			dump(c, d)
		}
	}
	dump(root, 0)
	return b.String()
}

func jsonString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\t':
			b.WriteString(`\t`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\b':
			b.WriteString(`\b`)
		case r == '\f':
			b.WriteString(`\f`)
		case r < 0x20:
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}
