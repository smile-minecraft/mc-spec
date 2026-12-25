package docs

import (
	"strings"
)

// ParseJavadoc parses one Javadoc HTML page into the declared type symbol plus
// one symbol per documented member (method, constructor, field or enum
// constant).
//
// Both the modern (JDK 17+, section.detail) and the legacy (li.blockList)
// Javadoc layouts are supported, so Paper, Folia and Adventure reference pages
// all parse with the same code.
func ParseJavadoc(in Source) ([]Symbol, error) {
	doc := parseHTML(string(in.Content))
	typeSig := findTypeSignature(doc)
	if typeSig == nil {
		// Package summaries and index pages declare no type of their own.
		return nil, nil
	}

	containers := memberContainers(doc)
	declSig := cleanText(typeSig)
	kind, name := parseTypeDeclaration(declSig)
	if elem := typeSig.find(func(n *htmlNode) bool { return n.classContains("element-name") }); elem != nil {
		if text := cleanText(elem); text != "" {
			name = trimTypeArguments(text)
		}
	}
	if name == "" {
		return nil, nil
	}

	pkg := findPackage(doc)
	typeDep := findTypeDeprecation(doc, containers)
	description := findTypeDescription(doc, containers)

	symbols := make([]Symbol, 0, len(containers)+1)
	typeSym := Symbol{
		Module:          in.Module,
		CoreVersion:     in.CoreVersion,
		Kind:            kind,
		Package:         pkg,
		Owner:           name,
		Name:            name,
		Signature:       declSig,
		Summary:         Summarize(description),
		Body:            buildDocBody(description, typeDep, nil),
		Deprecated:      typeDep.deprecated,
		DeprecatedSince: typeDep.since,
		Replacement:     typeDep.replacement,
		ForRemoval:      typeDep.forRemoval,
		SourceURL:       in.SourceURL,
	}
	typeSym.normalize()
	symbols = append(symbols, typeSym)

	for _, container := range containers {
		sym, ok := parseJavadocMember(container, in, pkg, name)
		if !ok {
			continue
		}
		symbols = append(symbols, sym)
	}
	return symbols, nil
}

// parseJavadocMember builds the symbol of one documented member.
func parseJavadocMember(container *htmlNode, in Source, pkg, owner string) (Symbol, bool) {
	sigNode := container.find(hasMemberSignature)
	if sigNode == nil {
		return Symbol{}, false
	}
	sig := cleanText(sigNode)
	if sig == "" {
		return Symbol{}, false
	}
	name, returnType, params := splitMemberSignature(sig)
	if elem := container.find(func(n *htmlNode) bool { return n.classContains("element-name") }); elem != nil {
		if text := cleanText(elem); text != "" {
			name = text
		}
	}
	if name == "" {
		if head := container.find(func(n *htmlNode) bool { return n.tag == "h3" || n.tag == "h4" }); head != nil {
			name = cleanText(head)
		}
	}
	if name == "" {
		return Symbol{}, false
	}

	kind := memberKind(name, owner, sig)
	dep := deprecationFromNode(container.find(func(n *htmlNode) bool {
		return n.tag != "" && n.classContains("deprecat")
	}))
	description := findMemberDescription(container)
	notes := findMemberNotes(container)

	sym := Symbol{
		Module:          in.Module,
		CoreVersion:     in.CoreVersion,
		Kind:            kind,
		Package:         pkg,
		Owner:           owner,
		Name:            name,
		Signature:       sig,
		ReturnType:      returnType,
		Parameters:      params,
		Summary:         Summarize(description),
		Body:            buildDocBody(description, dep, notes),
		Deprecated:      dep.deprecated || strings.Contains(sig, "@Deprecated"),
		DeprecatedSince: dep.since,
		Replacement:     dep.replacement,
		ForRemoval:      dep.forRemoval,
		SourceURL:       in.SourceURL,
	}
	if sym.DeprecatedSince == "" {
		sym.DeprecatedSince = ParseSince(sig)
	}
	sym.normalize()
	return sym, true
}

// findTypeSignature returns the node that carries the type declaration.
func findTypeSignature(doc *htmlNode) *htmlNode {
	candidates := doc.findAll(func(n *htmlNode) bool {
		if n.tag == "" || n.tag == "pre" {
			return false
		}
		return n.classContains("type-signature") || n.classContains("signature")
	})
	for _, c := range candidates {
		if isTypeDeclaration(cleanText(c)) {
			return c
		}
	}
	for _, pre := range doc.findAll(func(n *htmlNode) bool { return n.tag == "pre" }) {
		if isTypeDeclaration(cleanText(pre)) {
			return pre
		}
	}
	return nil
}

// isTypeDeclaration reports whether a signature declares a type rather than a
// member.
func isTypeDeclaration(sig string) bool {
	if sig == "" || strings.Contains(sig, "(") {
		return false
	}
	kind, name := parseTypeDeclaration(sig)
	return kind != "" && name != ""
}

// parseTypeDeclaration extracts the kind and the simple name of a type
// declaration such as "public interface RegionScheduler".
func parseTypeDeclaration(sig string) (string, string) {
	fields := strings.Fields(stripAnnotations(sig))
	for i, field := range fields {
		kind := ""
		switch field {
		case "@interface":
			kind = "annotation"
		case "class":
			kind = "class"
		case "interface":
			kind = "interface"
		case "enum":
			kind = "enum"
		case "record":
			kind = "record"
		default:
			continue
		}
		if i+1 < len(fields) {
			return kind, trimTypeArguments(fields[i+1])
		}
		return kind, ""
	}
	return "", ""
}

// trimTypeArguments removes the generic arguments from a type name.
func trimTypeArguments(name string) string {
	if at := strings.IndexAny(name, "<"); at >= 0 {
		name = name[:at]
	}
	return strings.TrimSpace(name)
}

// findPackage returns the package declared by a Javadoc page.
func findPackage(doc *htmlNode) string {
	for _, node := range doc.findAll(func(n *htmlNode) bool {
		if n.tag == "" {
			return false
		}
		return n.classContains("sub-title") || n.classContains("subtitle") ||
			n.hasClass("package") || n.classContains("package-label")
	}) {
		text := cleanText(node)
		text = strings.TrimSpace(strings.TrimPrefix(text, "Package"))
		text = strings.TrimSpace(strings.TrimPrefix(text, ":"))
		if text != "" && !strings.ContainsAny(text, " \t") {
			return text
		}
	}
	return ""
}

// findTypeDescription returns the class level documentation block.
func findTypeDescription(doc *htmlNode, containers []*htmlNode) string {
	for _, section := range doc.findAll(func(n *htmlNode) bool {
		if n.tag == "" {
			return false
		}
		return n.hasClass("class-description") || n.hasClass("description")
	}) {
		if isInsideAny(section, containers) {
			continue
		}
		if block := section.find(func(n *htmlNode) bool { return n.hasClass("block") }); block != nil {
			if text := cleanText(block); text != "" {
				return text
			}
		}
		if text := cleanText(section); text != "" {
			return text
		}
	}
	var out string
	doc.walk(func(n *htmlNode) bool {
		if out != "" {
			return false
		}
		if n.tag == "" {
			return true
		}
		if isInsideAny(n, containers) {
			return false
		}
		if n.hasClass("block") {
			out = cleanText(n)
			return false
		}
		return true
	})
	return out
}

// findMemberDescription returns the documentation block of one member.
func findMemberDescription(container *htmlNode) string {
	if block := container.find(func(n *htmlNode) bool { return n.hasClass("block") }); block != nil {
		return cleanText(block)
	}
	return ""
}

// findMemberNotes renders the javadoc "Parameters / Returns / Throws" notes of
// one member as plain text lines.
func findMemberNotes(container *htmlNode) []string {
	notes := container.find(func(n *htmlNode) bool { return n.hasClass("notes") })
	if notes == nil {
		return nil
	}
	var out []string
	var term string
	notes.walk(func(n *htmlNode) bool {
		if n.tag == "" {
			return true
		}
		switch n.tag {
		case "dt":
			term = strings.TrimSuffix(cleanText(n), ":")
			return false
		case "dd":
			detail := cleanText(n)
			if detail == "" {
				return false
			}
			if term != "" {
				out = append(out, term+": "+detail)
			} else {
				out = append(out, detail)
			}
			return false
		}
		return true
	})
	return out
}

// hasMemberSignature reports whether the node carries a member signature.
func hasMemberSignature(n *htmlNode) bool {
	if n == nil || n.tag == "" {
		return false
	}
	if n.classContains("member-signature") {
		return true
	}
	return n.tag == "pre"
}

// memberContainers returns the nodes that each document one member, in
// document order.
func memberContainers(doc *htmlNode) []*htmlNode {
	var candidates []*htmlNode
	doc.walk(func(n *htmlNode) bool {
		if n.tag == "" {
			return true
		}
		switch {
		case n.hasClass("detail"):
			candidates = append(candidates, n)
		case n.tag == "li" && n.classContains("blocklist"):
			if n.find(hasMemberSignature) != nil {
				candidates = append(candidates, n)
			}
		}
		return true
	})
	out := make([]*htmlNode, 0, len(candidates))
	for _, candidate := range candidates {
		nested := false
		for _, other := range candidates {
			if other != candidate && candidate.contains(other) {
				nested = true
				break
			}
		}
		if !nested {
			out = append(out, candidate)
		}
	}
	return out
}

// isInsideAny reports whether n is or lives inside one of containers.
func isInsideAny(n *htmlNode, containers []*htmlNode) bool {
	for parent := n; parent != nil; parent = parent.parent {
		for _, container := range containers {
			if parent == container {
				return true
			}
		}
	}
	return false
}

// deprecationInfo is the structured deprecation data extracted from one
// documentation block.
type deprecationInfo struct {
	deprecated  bool
	forRemoval  bool
	since       string
	label       string
	comment     string
	replacement string
}

// findTypeDeprecation returns the deprecation notice of the declared type.
func findTypeDeprecation(doc *htmlNode, containers []*htmlNode) deprecationInfo {
	node := doc.find(func(n *htmlNode) bool {
		if n.tag == "" || !n.classContains("deprecat") {
			return false
		}
		return !isInsideAny(n, containers)
	})
	return deprecationFromNode(node)
}

// deprecationFromNode builds the deprecation information of the node that
// carries a deprecation marker, or the zero value when node is nil.
func deprecationFromNode(node *htmlNode) deprecationInfo {
	if node == nil {
		return deprecationInfo{}
	}
	info := deprecationInfo{deprecated: true}

	label := ""
	comment := ""
	node.walk(func(n *htmlNode) bool {
		if n.tag == "" {
			return true
		}
		switch {
		case n.classContains("comment"):
			if comment == "" {
				comment = cleanText(n)
			}
			return false
		case n.classContains("label"):
			if label == "" {
				label = cleanText(n)
			}
			return false
		}
		return true
	})
	if label == "" {
		label = cleanText(node)
	}
	if comment == "" && node.parent != nil && !node.classContains("block") {
		if sibling := node.parent.find(func(n *htmlNode) bool { return n.classContains("comment") }); sibling != nil {
			comment = cleanText(sibling)
		}
	}
	if comment == "" && node.parent != nil && !node.classContains("block") {
		if text := cleanText(node.parent); text != "" && text != label {
			comment = text
		}
	}

	label = CollapseWhitespace(StripInlineTags(label))
	comment = CollapseWhitespace(StripInlineTags(comment))
	info.label = label
	info.comment = comment
	combined := strings.ToLower(label + " " + comment)
	info.forRemoval = strings.Contains(combined, "for removal") || strings.Contains(combined, "will be removed")
	info.since = ParseSince(combined)
	info.replacement = ExtractReplacement(comment, false)
	if info.replacement == "" {
		info.replacement = ExtractReplacement(label, false)
	}
	return info
}

// notice renders the deprecation information as the documentation text that is
// stored in the symbol body.
func (d deprecationInfo) notice() string {
	if !d.deprecated {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("Deprecated")
	if d.forRemoval {
		sb.WriteString(" (for removal)")
	}
	if d.since != "" {
		sb.WriteString(" since " + d.since)
	}
	sb.WriteString(".")
	if d.comment != "" {
		sb.WriteString(" " + d.comment)
	} else if d.label != "" && !isGenericDeprecationLabel(d.label) {
		sb.WriteString(" " + d.label)
	}
	if d.replacement != "" {
		sb.WriteString(" Replacement: " + d.replacement + ".")
	}
	return CollapseWhitespace(sb.String())
}

// isGenericDeprecationLabel reports whether a deprecation label carries no
// information beyond the fact that the API is deprecated.
func isGenericDeprecationLabel(label string) bool {
	lower := strings.ToLower(strings.TrimSpace(label))
	if lower == "" || lower == "deprecated" || lower == "deprecated." {
		return true
	}
	return strings.HasPrefix(lower, "deprecated,") || strings.HasPrefix(lower, "deprecated:")
}

// buildDocBody joins the description, the deprecation notice and the javadoc
// notes into the full documentation text stored for a symbol.
func buildDocBody(description string, dep deprecationInfo, notes []string) string {
	parts := make([]string, 0, 3)
	if description != "" {
		parts = append(parts, description)
	}
	if notice := dep.notice(); notice != "" {
		parts = append(parts, notice)
	}
	if len(notes) > 0 {
		parts = append(parts, strings.Join(notes, "\n"))
	}
	return strings.Join(parts, "\n\n")
}

// memberKind classifies a member declaration as method, constructor or field.
func memberKind(name, owner, signature string) string {
	if strings.Contains(signature, "(") {
		if name == owner {
			return "constructor"
		}
		return "method"
	}
	return "field"
}

// javaModifiers are the Java declaration modifiers stripped while splitting a
// member signature.
var javaModifiers = map[string]bool{
	"public": true, "protected": true, "private": true, "static": true,
	"abstract": true, "final": true, "default": true, "synchronized": true,
	"native": true, "strictfp": true, "transient": true, "volatile": true,
	"sealed": true, "non-sealed": true,
}

// splitMemberSignature splits a Java member declaration into its name, return type
// and parameter list.
func splitMemberSignature(signature string) (string, string, []Parameter) {
	sig := strings.TrimSpace(stripAnnotations(signature))
	open := strings.IndexByte(sig, '(')
	if open < 0 {
		fields := dropJavaModifiers(strings.Fields(sig))
		if len(fields) == 0 {
			return "", "", nil
		}
		name := fields[len(fields)-1]
		return name, strings.Join(fields[:len(fields)-1], " "), nil
	}
	head := strings.TrimSpace(sig[:open])
	fields := dropJavaModifiers(strings.Fields(head))
	name := ""
	returnType := ""
	if len(fields) > 0 {
		name = fields[len(fields)-1]
		returnType = strings.Join(fields[:len(fields)-1], " ")
	}
	inner := ""
	if close := matchParen(sig, open); close > open {
		inner = sig[open+1 : close]
	}
	return name, returnType, splitParameters(inner)
}

// dropJavaModifiers removes the leading declaration modifiers.
func dropJavaModifiers(fields []string) []string {
	i := 0
	for i < len(fields) && javaModifiers[fields[i]] {
		i++
	}
	return fields[i:]
}

// matchParen returns the index of the parenthesis that closes the one at open.
func matchParen(s string, open int) int {
	depth := 0
	for i := open; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// splitParameters splits a Java parameter list into named parameters.
func splitParameters(inner string) []Parameter {
	inner = strings.TrimSpace(inner)
	if inner == "" {
		return nil
	}
	var out []Parameter
	depth := 0
	start := 0
	for i := 0; i < len(inner); i++ {
		switch inner[i] {
		case '<', '(', '[':
			depth++
		case '>', ')', ']':
			depth--
		case ',':
			if depth == 0 {
				out = appendParameter(out, inner[start:i])
				start = i + 1
			}
		}
	}
	out = appendParameter(out, inner[start:])
	return out
}

// appendParameter parses one "Type name" parameter declaration.
func appendParameter(out []Parameter, raw string) []Parameter {
	param := strings.TrimSpace(stripAnnotations(raw))
	param = strings.TrimSpace(strings.TrimPrefix(param, "final "))
	if param == "" {
		return out
	}
	fields := strings.Fields(param)
	if len(fields) >= 2 && isJavaIdentifier(fields[len(fields)-1]) {
		name := fields[len(fields)-1]
		return append(out, Parameter{Name: name, Type: strings.Join(fields[:len(fields)-1], " ")})
	}
	return append(out, Parameter{Type: param})
}

// isJavaIdentifier reports whether s is a plain Java identifier.
func isJavaIdentifier(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		switch {
		case r == '_' || r == '$':
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z':
		case i > 0 && r >= '0' && r <= '9':
		default:
			return false
		}
	}
	return true
}

// stripAnnotations removes the Java annotations from a declaration, including
// their argument lists such as @Deprecated(since="1.19").
func stripAnnotations(s string) string {
	if !strings.Contains(s, "@") {
		return s
	}
	var sb strings.Builder
	for i := 0; i < len(s); {
		if s[i] != '@' {
			sb.WriteByte(s[i])
			i++
			continue
		}
		j := i + 1
		for j < len(s) && isJavaIdentifierByte(s[j]) {
			j++
		}
		for j < len(s) && (s[j] == ' ' || s[j] == '\t') {
			j++
		}
		if j < len(s) && s[j] == '(' {
			if close := matchParen(s, j); close > j {
				j = close + 1
			}
		}
		sb.WriteByte(' ')
		i = j
	}
	return sb.String()
}

// isJavaIdentifierByte reports whether b may appear in a Java identifier.
func isJavaIdentifierByte(b byte) bool {
	switch {
	case b == '_' || b == '$' || b == '.':
		return true
	case b >= 'a' && b <= 'z', b >= 'A' && b <= 'Z':
		return true
	case b >= '0' && b <= '9':
		return true
	default:
		return false
	}
}
