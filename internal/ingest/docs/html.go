package docs

import (
	"regexp"
	"strconv"
	"strings"
)

// htmlNode is one node of the small DOM built by parseHTML. Text nodes carry an
// empty tag and keep their content in text.
type htmlNode struct {
	tag      string
	attrs    map[string]string
	parent   *htmlNode
	children []*htmlNode
	data     string
	pre      bool
}

// voidElements are the HTML elements that never have children.
var voidElements = map[string]bool{
	"area": true, "base": true, "br": true, "col": true, "embed": true, "hr": true,
	"img": true, "input": true, "link": true, "meta": true, "param": true,
	"source": true, "track": true, "wbr": true,
}

// rawTextElements hold unparsed text until their closing tag.
var rawTextElements = map[string]bool{"script": true, "style": true}

// parseHTML builds a tolerant DOM from an HTML document. Unknown or unbalanced
// markup never fails the parse: unmatched end tags are ignored and unclosed
// elements are closed at the end of the document.
func parseHTML(src string) *htmlNode {
	root := &htmlNode{tag: "#document"}
	stack := []*htmlNode{root}
	i := 0
	for i < len(src) {
		next := strings.IndexByte(src[i:], '<')
		if next < 0 {
			stack[len(stack)-1].addText(src[i:])
			break
		}
		if next > 0 {
			stack[len(stack)-1].addText(src[i : i+next])
		}
		i += next
		rest := src[i:]
		switch {
		case strings.HasPrefix(rest, "<!--"):
			end := strings.Index(rest, "-->")
			if end < 0 {
				return root
			}
			i += end + 3
			continue
		case strings.HasPrefix(rest, "<!"), strings.HasPrefix(rest, "<?"):
			end := strings.IndexByte(rest, '>')
			if end < 0 {
				return root
			}
			i += end + 1
			continue
		}
		end := strings.IndexByte(rest, '>')
		if end < 0 {
			return root
		}
		raw := rest[1:end]
		i += end + 1

		if strings.HasPrefix(raw, "/") {
			tag := strings.ToLower(strings.TrimSpace(raw[1:]))
			for j := len(stack) - 1; j > 0; j-- {
				if stack[j].tag == tag {
					stack = stack[:j]
					break
				}
			}
			continue
		}

		trimmed := strings.TrimSpace(raw)
		selfClosing := strings.HasSuffix(trimmed, "/")
		tag, attrs := parseTag(strings.TrimSuffix(trimmed, "/"))
		if tag == "" {
			continue
		}
		parent := stack[len(stack)-1]
		node := &htmlNode{tag: tag, attrs: attrs, parent: parent, pre: parent.pre || tag == "pre"}
		parent.children = append(parent.children, node)

		if rawTextElements[tag] {
			closeAt := indexClosingTag(src[i:], tag)
			if closeAt < 0 {
				return root
			}
			i += closeAt
			continue
		}
		if selfClosing || voidElements[tag] {
			continue
		}
		stack = append(stack, node)
	}
	return root
}

// indexClosingTag returns the offset of the closing tag of name, or -1.
func indexClosingTag(src, name string) int {
	needle := "</" + name
	lower := strings.ToLower(src)
	return strings.Index(lower, needle)
}

// parseTag splits one tag body into its lower case name and its attributes.
func parseTag(raw string) (string, map[string]string) {
	raw = strings.TrimSpace(raw)
	attrs := make(map[string]string)
	i := 0
	for i < len(raw) && !isSpaceByte(raw[i]) {
		i++
	}
	tag := strings.ToLower(raw[:i])
	for i < len(raw) {
		for i < len(raw) && isSpaceByte(raw[i]) {
			i++
		}
		if i >= len(raw) {
			break
		}
		start := i
		for i < len(raw) && !isSpaceByte(raw[i]) && raw[i] != '=' {
			i++
		}
		name := strings.ToLower(raw[start:i])
		for i < len(raw) && isSpaceByte(raw[i]) {
			i++
		}
		value := ""
		if i < len(raw) && raw[i] == '=' {
			i++
			for i < len(raw) && isSpaceByte(raw[i]) {
				i++
			}
			if i < len(raw) && (raw[i] == '"' || raw[i] == '\'') {
				quote := raw[i]
				i++
				from := i
				for i < len(raw) && raw[i] != quote {
					i++
				}
				value = raw[from:i]
				if i < len(raw) {
					i++
				}
			} else {
				from := i
				for i < len(raw) && !isSpaceByte(raw[i]) {
					i++
				}
				value = raw[from:i]
			}
		}
		if name != "" {
			attrs[name] = decodeEntities(value)
		}
	}
	return tag, attrs
}

func isSpaceByte(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\f'
}

// addText appends a decoded text node to n.
func (n *htmlNode) addText(s string) {
	if s == "" {
		return
	}
	n.children = append(n.children, &htmlNode{parent: n, data: decodeEntities(s), pre: n.pre})
}

// namedEntities covers the entities Javadoc output actually emits.
var namedEntities = map[string]string{
	"amp": "&", "lt": "<", "gt": ">", "quot": "\"", "apos": "'", "nbsp": " ",
	"hellip": "…", "mdash": "—", "ndash": "–", "copy": "©", "reg": "®",
	"laquo": "«", "raquo": "»", "middot": "·", "times": "×", "deg": "°",
	"lsquo": "'", "rsquo": "'", "ldquo": "\"", "rdquo": "\"",
}

// entityPattern matches one named or numeric HTML entity reference.
var entityPattern = regexp.MustCompile(`&(#x?[0-9A-Fa-f]+|[A-Za-z]\w*);`)

// decodeEntities replaces the HTML entity references found in s.
func decodeEntities(s string) string {
	if !strings.Contains(s, "&") {
		return s
	}
	return entityPattern.ReplaceAllStringFunc(s, func(match string) string {
		body := match[1 : len(match)-1]
		if strings.HasPrefix(body, "#") {
			num := body[1:]
			base := 10
			if strings.HasPrefix(num, "x") || strings.HasPrefix(num, "X") {
				base = 16
				num = num[1:]
			}
			value, err := strconv.ParseInt(num, base, 32)
			if err != nil || value <= 0 {
				return match
			}
			return string(rune(value))
		}
		if decoded, ok := namedEntities[strings.ToLower(body)]; ok {
			return decoded
		}
		return match
	})
}

// walk visits n and its descendants in document order until fn returns false.
func (n *htmlNode) walk(fn func(*htmlNode) bool) {
	if n == nil {
		return
	}
	if !fn(n) {
		return
	}
	for _, child := range n.children {
		child.walk(fn)
	}
}

// find returns the first node matching match in document order.
func (n *htmlNode) find(match func(*htmlNode) bool) *htmlNode {
	var found *htmlNode
	n.walk(func(x *htmlNode) bool {
		if found != nil {
			return false
		}
		if match(x) {
			found = x
			return false
		}
		return true
	})
	return found
}

// findAll returns every node matching match in document order.
func (n *htmlNode) findAll(match func(*htmlNode) bool) []*htmlNode {
	var out []*htmlNode
	n.walk(func(x *htmlNode) bool {
		if match(x) {
			out = append(out, x)
		}
		return true
	})
	return out
}

// contains reports whether target is n or one of its descendants.
func (n *htmlNode) contains(target *htmlNode) bool {
	if n == nil || target == nil {
		return false
	}
	found := false
	n.walk(func(x *htmlNode) bool {
		if found {
			return false
		}
		if x == target {
			found = true
			return false
		}
		return true
	})
	return found
}

// classList returns the lower cased class names of the node.
func (n *htmlNode) classList() []string {
	if n == nil || n.attrs == nil {
		return nil
	}
	raw := n.attrs["class"]
	if raw == "" {
		return nil
	}
	fields := strings.Fields(raw)
	for i, f := range fields {
		fields[i] = strings.ToLower(f)
	}
	return fields
}

// hasClass reports whether the node carries exactly this class.
func (n *htmlNode) hasClass(class string) bool {
	want := strings.ToLower(class)
	for _, c := range n.classList() {
		if c == want {
			return true
		}
	}
	return false
}

// classContains reports whether any class of the node contains sub.
func (n *htmlNode) classContains(sub string) bool {
	want := strings.ToLower(sub)
	for _, c := range n.classList() {
		if strings.Contains(c, want) {
			return true
		}
	}
	return false
}

// text returns the concatenated text content of the node.
func (n *htmlNode) text() string {
	var sb strings.Builder
	n.writeText(&sb)
	return sb.String()
}

// writeText appends the text content of n to sb. Script and style content is
// dropped and a line break element becomes a newline.
func (n *htmlNode) writeText(sb *strings.Builder) {
	if n == nil {
		return
	}
	if n.tag == "" {
		sb.WriteString(n.data)
		return
	}
	if n.tag == "br" {
		sb.WriteString("\n")
		return
	}
	for _, child := range n.children {
		child.writeText(sb)
	}
}

// cleanText returns the node text with whitespace collapsed into single spaces.
func cleanText(n *htmlNode) string {
	if n == nil {
		return ""
	}
	return CollapseWhitespace(n.text())
}
