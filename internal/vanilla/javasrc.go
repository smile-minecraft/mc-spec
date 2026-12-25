package vanilla

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Member kinds stored in vanilla_src.member_kind.
const (
	// MemberKindClass marks the chunk that covers a whole class body.
	MemberKindClass = "class"
	// MemberKindMethod marks the chunk that covers one method.
	MemberKindMethod = "method"
)

// Chunk is one class or method extracted from decompiled Java source.
type Chunk struct {
	ClassName  string
	Package    string
	Member     string
	MemberKind string
	Signature  string
	Descriptor string
	Body       string
	BodyLines  int
	LineStart  int
	LineEnd    int
	SourceFile string
}

// packagePattern matches the package declaration of a Java file.
var packagePattern = regexp.MustCompile(`^\s*package\s+([\w.]+)\s*;`)

// typeDeclPattern matches a class, interface, enum or record declaration.
var typeDeclPattern = regexp.MustCompile(`(?:^|[^\w$])(?:class|interface|enum|record)\s+([A-Za-z_$][\w$]*)`)

// controlKeywords are the block openers that look like a method header but are
// not methods.
var controlKeywords = map[string]bool{
	"if": true, "else": true, "for": true, "while": true, "switch": true,
	"case": true, "default": true, "catch": true, "finally": true, "try": true,
	"synchronized": true, "do": true, "return": true, "new": true, "throw": true,
	"assert": true, "static": true,
}

// SplitJava extracts the class and method chunks of one decompiled Java file.
//
// The splitter is deliberately line oriented: it tracks the brace depth while
// ignoring comments and literals, then reports the top level type declarations
// and the methods declared directly in their body. Decompilers emit the type and
// method headers on a single line, which is the shape this relies on.
func SplitJava(sourceFile, source string) []Chunk {
	normalized := strings.ReplaceAll(source, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")
	if len(lines) == 0 {
		return nil
	}
	pkg := parsePackage(lines)
	before, after := depthTable(lines)

	chunks := make([]Chunk, 0, 8)
	for i := 0; i < len(lines); {
		name, ok := parseTypeDecl(lines[i])
		if !ok || before[i] != 0 {
			i++
			continue
		}
		bodyStart := -1
		for j := i; j < len(lines); j++ {
			if after[j] > 0 {
				bodyStart = j
				break
			}
		}
		if bodyStart < 0 {
			break
		}
		classEnd := len(lines) - 1
		for j := bodyStart; j < len(lines); j++ {
			if after[j] == 0 {
				classEnd = j
				break
			}
		}

		className := name
		if pkg != "" {
			className = pkg + "." + name
		}
		chunks = append(chunks, Chunk{
			ClassName:  className,
			Package:    pkg,
			MemberKind: MemberKindClass,
			Signature:  className,
			Descriptor: MemberKindClass,
			Body:       strings.Join(lines[i:classEnd+1], "\n"),
			BodyLines:  classEnd - i + 1,
			LineStart:  i + 1,
			LineEnd:    classEnd + 1,
			SourceFile: sourceFile,
		})
		chunks = append(chunks, methodChunks(lines, before, after, bodyStart, classEnd, className, pkg, sourceFile)...)
		i = classEnd + 1
	}
	return chunks
}

// methodChunks extracts the methods declared directly in a class body.
func methodChunks(lines []string, before, after []int, bodyStart, classEnd int, className, pkg, sourceFile string) []Chunk {
	chunks := make([]Chunk, 0, 8)
	for i := bodyStart; i <= classEnd; i++ {
		if before[i] != 1 {
			continue
		}
		name, signature, ok := parseMethodHeader(lines[i])
		if !ok {
			continue
		}
		end := classEnd
		for j := i; j <= classEnd; j++ {
			if after[j] <= 1 {
				end = j
				break
			}
		}
		chunks = append(chunks, Chunk{
			ClassName:  className,
			Package:    pkg,
			Member:     name,
			MemberKind: MemberKindMethod,
			Signature:  signature,
			Descriptor: signature,
			Body:       strings.Join(lines[i:end+1], "\n"),
			BodyLines:  end - i + 1,
			LineStart:  i + 1,
			LineEnd:    end + 1,
			SourceFile: sourceFile,
		})
		i = end
	}
	return chunks
}

// parsePackage returns the package declaration of a Java file.
func parsePackage(lines []string) string {
	for _, line := range lines {
		if match := packagePattern.FindStringSubmatch(line); match != nil {
			return match[1]
		}
	}
	return ""
}

// parseTypeDecl reports whether a line declares a type and returns its name.
func parseTypeDecl(line string) (string, bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "*") || strings.HasPrefix(trimmed, "/*") {
		return "", false
	}
	if !strings.Contains(trimmed, "{") {
		return "", false
	}
	if strings.Contains(trimmed, "new ") {
		return "", false
	}
	match := typeDeclPattern.FindStringSubmatch(trimmed)
	if match == nil {
		return "", false
	}
	return match[1], true
}

// parseMethodHeader reports whether a line opens a method body and returns the
// method name and its normalized signature.
func parseMethodHeader(line string) (string, string, bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "*") || strings.HasPrefix(trimmed, "/*") {
		return "", "", false
	}
	if !strings.HasSuffix(trimmed, "{") {
		return "", "", false
	}
	head := strings.TrimSpace(strings.TrimSuffix(trimmed, "{"))
	open := strings.Index(head, "(")
	if open < 0 {
		return "", "", false
	}
	prefix := head[:open]
	name := trailingIdentifier(prefix)
	if name == "" || controlKeywords[name] {
		return "", "", false
	}
	rest := strings.TrimSpace(prefix[:len(prefix)-len(name)])
	if rest == "" || rest == "new" || strings.HasSuffix(rest, " new") {
		return "", "", false
	}
	if _, isType := parseTypeDecl(head + "{"); isType {
		return "", "", false
	}
	return name, collapseSpaces(head), true
}

// collapseSpaces folds runs of whitespace into a single space.
func collapseSpaces(value string) string {
	return strings.Join(strings.Fields(value), " ")
}

// depthTable returns the brace depth before and after every line.
func depthTable(lines []string) (before, after []int) {
	before = make([]int, len(lines))
	after = make([]int, len(lines))
	depth := 0
	inBlockComment := false
	for i, line := range lines {
		before[i] = depth
		depth += braceDelta(line, &inBlockComment)
		if depth < 0 {
			depth = 0
		}
		after[i] = depth
	}
	return before, after
}

// braceDelta returns the net number of braces on a line, ignoring braces inside
// comments and literals.
func braceDelta(line string, inBlockComment *bool) int {
	runes := []rune(line)
	delta := 0
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if *inBlockComment {
			if r == '*' && i+1 < len(runes) && runes[i+1] == '/' {
				*inBlockComment = false
				i++
			}
			continue
		}
		switch r {
		case '/':
			if i+1 < len(runes) {
				switch runes[i+1] {
				case '/':
					return delta
				case '*':
					*inBlockComment = true
					i++
					continue
				}
			}
		case '"':
			i = skipLiteral(runes, i, '"')
		case '\'':
			i = skipLiteral(runes, i, '\'')
		case '{':
			delta++
		case '}':
			delta--
		}
	}
	return delta
}

// skipLiteral returns the index of the closing quote of a literal, honouring
// escape sequences.
func skipLiteral(runes []rune, start int, quote rune) int {
	for i := start + 1; i < len(runes); i++ {
		switch runes[i] {
		case '\\':
			i++
		case quote:
			return i
		}
	}
	return len(runes) - 1
}

// CollectChunks walks a decompiled source tree and splits every Java file it
// finds, in a stable order.
func CollectChunks(root string) ([]Chunk, error) {
	files := make([]string, 0, 64)
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		if !strings.EqualFold(filepath.Ext(path), ".java") {
			return nil
		}
		files = append(files, path)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("vanilla: scan %q: %w", root, err)
	}
	sort.Strings(files)

	chunks := make([]Chunk, 0, len(files)*8)
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			return nil, fmt.Errorf("vanilla: read %q: %w", file, err)
		}
		rel, err := filepath.Rel(root, file)
		if err != nil {
			rel = file
		}
		chunks = append(chunks, SplitJava(filepath.ToSlash(rel), string(data))...)
	}
	return chunks, nil
}
