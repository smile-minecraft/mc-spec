package docs

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// rustdocCrate is the subset of the rustdoc JSON format the parser reads.
type rustdocCrate struct {
	FormatVersion int                    `json:"format_version"`
	Root          json.RawMessage        `json:"root"`
	Index         map[string]rustdocItem `json:"index"`
	Paths         map[string]rustdocPath `json:"paths"`
}

// rustdocItem is one entry of the rustdoc index map.
type rustdocItem struct {
	CrateID     int                        `json:"crate_id"`
	Name        string                     `json:"name"`
	Visibility  json.RawMessage            `json:"visibility"`
	Docs        string                     `json:"docs"`
	Deprecation *rustdocDeprecation        `json:"deprecation"`
	Inner       map[string]json.RawMessage `json:"inner"`
}

// rustdocDeprecation is the #[deprecated] attribute of an item.
type rustdocDeprecation struct {
	Since *string `json:"since"`
	Note  string  `json:"note"`
}

// rustdocPath is one entry of the rustdoc paths map.
type rustdocPath struct {
	CrateID int      `json:"crate_id"`
	Path    []string `json:"path"`
	Kind    string   `json:"kind"`
}

// ParseRustdoc parses a rustdoc JSON document (rustdoc --output-format json)
// into one symbol per documented item: modules, structs, enums, traits,
// functions, type aliases, constants, statics and the methods of every inherent
// impl block.
func ParseRustdoc(in Source) ([]Symbol, error) {
	var crate rustdocCrate
	if err := json.Unmarshal(in.Content, &crate); err != nil {
		return nil, fmt.Errorf("docs: parse rustdoc json %q: %w", in.Path, err)
	}
	if len(crate.Index) == 0 {
		return nil, fmt.Errorf("docs: rustdoc json %q has no index", in.Path)
	}
	p := &rustdocParser{crate: &crate, in: in, seen: make(map[string]bool, len(crate.Index))}
	root := idString(crate.Root)
	if root == "" || !p.isModule(root) {
		root = p.findCrateRoot()
	}
	if root == "" {
		return nil, fmt.Errorf("docs: rustdoc json %q has no crate root module", in.Path)
	}
	p.walkModule(root, nil)
	return p.out, nil
}

// rustdocParser carries the traversal state of one rustdoc JSON document.
type rustdocParser struct {
	crate *rustdocCrate
	in    Source
	seen  map[string]bool
	out   []Symbol
}

// isModule reports whether the item is a module.
func (p *rustdocParser) isModule(id string) bool {
	item, ok := p.crate.Index[id]
	if !ok {
		return false
	}
	_, ok = item.Inner["module"]
	return ok
}

// findCrateRoot returns the id of the crate module, or the empty string.
func (p *rustdocParser) findCrateRoot() string {
	ids := make([]string, 0, len(p.crate.Index))
	for id := range p.crate.Index {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		item := p.crate.Index[id]
		raw, ok := item.Inner["module"]
		if !ok {
			continue
		}
		var module struct {
			IsCrate bool `json:"is_crate"`
		}
		if json.Unmarshal(raw, &module) == nil && module.IsCrate {
			return id
		}
	}
	return ""
}

// walkModule emits the symbol of one module and visits every item it declares.
func (p *rustdocParser) walkModule(id string, parentPath []string) {
	if p.seen[id] {
		return
	}
	item, ok := p.crate.Index[id]
	if !ok {
		return
	}
	p.seen[id] = true

	modulePath := appendPath(parentPath, item.Name)
	raw := item.Inner["module"]
	var module struct {
		Items []json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(raw, &module); err != nil {
		return
	}
	if sym, ok := p.buildSymbol(item, "module", modulePath, ""); ok {
		p.out = append(p.out, sym)
	}
	for _, rawID := range module.Items {
		p.walkItem(idString(rawID), modulePath)
	}
}

// walkItem dispatches on the kind of one indexed item.
func (p *rustdocParser) walkItem(id string, modulePath []string) {
	if id == "" || p.seen[id] {
		return
	}
	item, ok := p.crate.Index[id]
	if !ok {
		return
	}
	kind := innerKind(item)
	switch kind {
	case "module":
		p.walkModule(id, modulePath)
	case "impl":
		p.seen[id] = true
		p.walkImpl(id, modulePath)
	case "use", "extern_crate", "primitive", "struct_field", "variant", "assoc_type":
		p.seen[id] = true
	case "":
		p.seen[id] = true
	default:
		p.seen[id] = true
		owner := strings.Join(modulePath, "::")
		if owner == "" {
			owner = item.Name
		}
		if sym, ok := p.buildSymbol(item, kind, modulePath, owner); ok {
			p.out = append(p.out, sym)
		}
	}
}

// walkImpl emits the associated items of one inherent impl block. Trait impls
// are skipped because they duplicate the trait declaration.
func (p *rustdocParser) walkImpl(id string, modulePath []string) {
	item := p.crate.Index[id]
	raw, ok := item.Inner["impl"]
	if !ok {
		return
	}
	var impl struct {
		For         json.RawMessage   `json:"for"`
		Trait       json.RawMessage   `json:"trait"`
		Items       []json.RawMessage `json:"items"`
		IsNegative  bool              `json:"is_negative"`
		IsSynthetic bool              `json:"is_synthetic"`
	}
	if err := json.Unmarshal(raw, &impl); err != nil {
		return
	}
	if impl.IsNegative || impl.IsSynthetic || len(impl.Trait) > 0 && string(impl.Trait) != "null" {
		return
	}
	owner := stripTypeGenerics(renderRustType(impl.For))
	if owner == "" {
		return
	}
	for _, rawID := range impl.Items {
		childID := idString(rawID)
		if childID == "" || p.seen[childID] {
			continue
		}
		child, ok := p.crate.Index[childID]
		if !ok {
			continue
		}
		p.seen[childID] = true
		kind := innerKind(child)
		switch kind {
		case "function", "constant", "type_alias":
			if sym, ok := p.buildSymbol(child, kind, modulePath, owner); ok {
				p.out = append(p.out, sym)
			}
		}
	}
}

// buildSymbol renders one item into a symbol. owner is the owning type for an
// associated item and the module path for a free item.
func (p *rustdocParser) buildSymbol(item rustdocItem, kind string, modulePath []string, owner string) (Symbol, bool) {
	if item.Name == "" {
		return Symbol{}, false
	}
	sig, returnType, params := p.renderSignature(kind, item)
	if sig == "" {
		return Symbol{}, false
	}
	if owner == "" {
		owner = item.Name
	}
	sym := Symbol{
		Module:      p.in.Module,
		CoreVersion: p.in.CoreVersion,
		Kind:        rustSymbolKind(kind),
		Package:     strings.Join(modulePath, "::"),
		Owner:       owner,
		Name:        item.Name,
		Signature:   sig,
		ReturnType:  returnType,
		Parameters:  params,
		Summary:     Summarize(item.Docs),
		SourceURL:   p.in.SourceURL,
	}

	dep := deprecationInfo{}
	if item.Deprecation != nil {
		dep.deprecated = true
		if item.Deprecation.Since != nil {
			dep.since = strings.TrimSpace(*item.Deprecation.Since)
		}
		dep.comment = CollapseWhitespace(item.Deprecation.Note)
		lower := strings.ToLower(dep.comment)
		dep.forRemoval = strings.Contains(lower, "for removal") || strings.Contains(lower, "will be removed")
		dep.replacement = ExtractReplacement(dep.comment, true)
		sym.Deprecated = true
		sym.DeprecatedSince = dep.since
		sym.ForRemoval = dep.forRemoval
		sym.Replacement = dep.replacement
	}
	sym.Body = buildDocBody(strings.TrimSpace(item.Docs), dep, nil)
	sym.normalize()
	return sym, true
}

// renderSignature renders the declaration line of one item.
func (p *rustdocParser) renderSignature(kind string, item rustdocItem) (string, string, []Parameter) {
	prefix := visibilityPrefix(item)
	name := item.Name
	switch kind {
	case "module":
		return prefix + "mod " + name, "", nil
	case "struct":
		return prefix + "struct " + name + genericsOf(item, kind), "", nil
	case "enum":
		return prefix + "enum " + name + genericsOf(item, kind), "", nil
	case "union":
		return prefix + "union " + name + genericsOf(item, kind), "", nil
	case "trait", "trait_alias":
		return prefix + "trait " + name + genericsOf(item, kind), "", nil
	case "macro":
		return "macro_rules! " + name, "", nil
	case "type_alias":
		ty := aliasType(item)
		line := prefix + "type " + name + genericsOf(item, kind)
		if ty != "" {
			line += " = " + ty
		}
		return line, ty, nil
	case "constant":
		ty := associatedType(item, kind)
		line := prefix + "const " + name
		if ty != "" {
			line += ": " + ty
		}
		return line, ty, nil
	case "static":
		ty := associatedType(item, kind)
		line := prefix + "static " + name
		if ty != "" {
			line += ": " + ty
		}
		return line, ty, nil
	case "function":
		return p.renderFunction(item, prefix)
	default:
		return "", "", nil
	}
}

// renderFunction renders a function or method declaration.
func (p *rustdocParser) renderFunction(item rustdocItem, prefix string) (string, string, []Parameter) {
	raw, ok := item.Inner["function"]
	if !ok {
		return "", "", nil
	}
	var fn struct {
		Sig struct {
			Inputs []json.RawMessage `json:"inputs"`
			Output json.RawMessage   `json:"output"`
		} `json:"sig"`
		Header struct {
			IsConst  bool `json:"is_const"`
			IsUnsafe bool `json:"is_unsafe"`
			IsAsync  bool `json:"is_async"`
		} `json:"header"`
	}
	if err := json.Unmarshal(raw, &fn); err != nil {
		return "", "", nil
	}

	var sb strings.Builder
	sb.WriteString(prefix)
	if fn.Header.IsConst {
		sb.WriteString("const ")
	}
	if fn.Header.IsAsync {
		sb.WriteString("async ")
	}
	if fn.Header.IsUnsafe {
		sb.WriteString("unsafe ")
	}
	sb.WriteString("fn ")
	sb.WriteString(item.Name)
	sb.WriteString(genericsOf(item, "function"))
	sb.WriteString("(")

	params := make([]Parameter, 0, len(fn.Sig.Inputs))
	rendered := make([]string, 0, len(fn.Sig.Inputs))
	for _, rawInput := range fn.Sig.Inputs {
		var pair []json.RawMessage
		if err := json.Unmarshal(rawInput, &pair); err != nil || len(pair) == 0 {
			continue
		}
		paramName := ""
		if len(pair) > 1 {
			paramName = idString(pair[0])
		}
		paramType := ""
		if len(pair) > 1 {
			paramType = renderRustType(pair[1])
		} else {
			paramType = renderRustType(pair[0])
		}
		switch {
		case paramName != "" && paramType != "":
			rendered = append(rendered, paramName+": "+paramType)
			params = append(params, Parameter{Name: paramName, Type: paramType})
		case paramType != "":
			rendered = append(rendered, paramType)
			params = append(params, Parameter{Type: paramType})
		}
	}
	sb.WriteString(strings.Join(rendered, ", "))
	sb.WriteString(")")

	returnType := renderRustType(fn.Sig.Output)
	if returnType != "" {
		sb.WriteString(" -> ")
		sb.WriteString(returnType)
	}
	return sb.String(), returnType, params
}

// genericsOf renders the generic parameter list of an item.
func genericsOf(item rustdocItem, kind string) string {
	raw, ok := item.Inner[kind]
	if !ok {
		return ""
	}
	var holder struct {
		Generics json.RawMessage `json:"generics"`
	}
	if err := json.Unmarshal(raw, &holder); err != nil || len(holder.Generics) == 0 {
		return ""
	}
	var generics struct {
		Params []struct {
			Name string `json:"name"`
		} `json:"params"`
	}
	if err := json.Unmarshal(holder.Generics, &generics); err != nil {
		return ""
	}
	names := make([]string, 0, len(generics.Params))
	for _, param := range generics.Params {
		if param.Name != "" {
			names = append(names, param.Name)
		}
	}
	if len(names) == 0 {
		return ""
	}
	return "<" + strings.Join(names, ", ") + ">"
}

// aliasType returns the aliased type of a type alias.
func aliasType(item rustdocItem) string {
	raw, ok := item.Inner["type_alias"]
	if !ok {
		return ""
	}
	var alias struct {
		Type json.RawMessage `json:"type"`
	}
	if err := json.Unmarshal(raw, &alias); err != nil {
		return ""
	}
	return renderRustType(alias.Type)
}

// associatedType returns the declared type of a constant or a static.
func associatedType(item rustdocItem, kind string) string {
	raw, ok := item.Inner[kind]
	if !ok {
		return ""
	}
	var holder struct {
		Type json.RawMessage `json:"type"`
	}
	if err := json.Unmarshal(raw, &holder); err != nil {
		return ""
	}
	return renderRustType(holder.Type)
}

// visibilityPrefix renders "pub " for public items.
func visibilityPrefix(item rustdocItem) string {
	trimmed := strings.TrimSpace(string(item.Visibility))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	var name string
	if json.Unmarshal(item.Visibility, &name) == nil {
		if name == "public" {
			return "pub "
		}
		return ""
	}
	return ""
}

// innerKind returns the single key of the inner object of an item.
func innerKind(item rustdocItem) string {
	for key := range item.Inner {
		return key
	}
	return ""
}

// rustSymbolKind maps a rustdoc item kind onto the stored symbol kind.
func rustSymbolKind(kind string) string {
	switch kind {
	case "function":
		return "function"
	case "struct":
		return "struct"
	case "enum":
		return "enum"
	case "union":
		return "union"
	case "trait", "trait_alias":
		return "trait"
	case "module":
		return "module"
	case "type_alias":
		return "type"
	case "constant":
		return "constant"
	case "static":
		return "static"
	case "macro":
		return "macro"
	default:
		return kind
	}
}

// idString normalises an item id, which rustdoc encodes either as a string or
// as a number.
func idString(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	if strings.HasPrefix(trimmed, "\"") {
		var s string
		if json.Unmarshal(raw, &s) == nil {
			return s
		}
	}
	return strings.Trim(trimmed, "\"")
}

// appendPath returns a copy of parent with name appended.
func appendPath(parent []string, name string) []string {
	if name == "" {
		return append([]string{}, parent...)
	}
	out := make([]string, 0, len(parent)+1)
	out = append(out, parent...)
	return append(out, name)
}

// stripTypeGenerics removes a trailing generic argument list from a type name.
func stripTypeGenerics(name string) string {
	if at := strings.IndexByte(name, '<'); at >= 0 {
		return strings.TrimSpace(name[:at])
	}
	return strings.TrimSpace(name)
}

// renderRustType renders one rustdoc JSON type into Rust source syntax.
func renderRustType(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		var plain string
		if json.Unmarshal(raw, &plain) == nil {
			return plain
		}
		return trimmed
	}
	if len(obj) == 1 {
		for key, value := range obj {
			switch key {
			case "primitive", "generic":
				var s string
				if json.Unmarshal(value, &s) == nil {
					return s
				}
			case "resolved_path":
				return renderResolvedPath(value)
			case "borrowed":
				var ref struct {
					Lifetime string          `json:"lifetime"`
					Mutable  bool            `json:"mutable"`
					Type     json.RawMessage `json:"type"`
				}
				if json.Unmarshal(value, &ref) == nil {
					out := "&"
					if ref.Lifetime != "" {
						out += ref.Lifetime + " "
					}
					if ref.Mutable {
						out += "mut "
					}
					return out + renderRustType(ref.Type)
				}
			case "tuple":
				var items []json.RawMessage
				if json.Unmarshal(value, &items) == nil {
					parts := make([]string, 0, len(items))
					for _, item := range items {
						parts = append(parts, renderRustType(item))
					}
					return "(" + strings.Join(parts, ", ") + ")"
				}
			case "slice":
				return "[" + renderRustType(value) + "]"
			case "array":
				var arr struct {
					Type json.RawMessage `json:"type"`
					Len  string          `json:"len"`
				}
				if json.Unmarshal(value, &arr) == nil {
					return "[" + renderRustType(arr.Type) + "; " + arr.Len + "]"
				}
			case "raw_pointer":
				var ptr struct {
					Mutable bool            `json:"is_mutable"`
					Type    json.RawMessage `json:"type"`
				}
				if json.Unmarshal(value, &ptr) == nil {
					if ptr.Mutable {
						return "*mut " + renderRustType(ptr.Type)
					}
					return "*const " + renderRustType(ptr.Type)
				}
			case "qualified_path":
				var q struct {
					Name     string          `json:"name"`
					SelfType json.RawMessage `json:"self_type"`
				}
				if json.Unmarshal(value, &q) == nil {
					return renderRustType(q.SelfType) + "::" + q.Name
				}
			case "impl_trait":
				var bounds []json.RawMessage
				if json.Unmarshal(value, &bounds) == nil {
					parts := make([]string, 0, len(bounds))
					for _, bound := range bounds {
						if rendered := renderRustBound(bound); rendered != "" {
							parts = append(parts, rendered)
						}
					}
					if len(parts) > 0 {
						return "impl " + strings.Join(parts, " + ")
					}
				}
			case "dyn_trait":
				var dyn struct {
					Traits []struct {
						Trait json.RawMessage `json:"trait"`
					} `json:"traits"`
				}
				if json.Unmarshal(value, &dyn) == nil {
					parts := make([]string, 0, len(dyn.Traits))
					for _, entry := range dyn.Traits {
						if rendered := renderResolvedPath(entry.Trait); rendered != "" {
							parts = append(parts, rendered)
						}
					}
					if len(parts) > 0 {
						return "dyn " + strings.Join(parts, " + ")
					}
				}
			case "infer":
				return "_"
			}
		}
	}
	return trimmed
}

// renderRustBound renders one trait bound of an impl_trait type.
func renderRustBound(raw json.RawMessage) string {
	var bound struct {
		TraitBound json.RawMessage `json:"trait_bound"`
		Outlives   string          `json:"outlives"`
		Use        json.RawMessage `json:"use"`
	}
	if err := json.Unmarshal(raw, &bound); err != nil {
		return ""
	}
	if bound.Outlives != "" {
		return bound.Outlives
	}
	if len(bound.TraitBound) > 0 {
		var tb struct {
			Trait json.RawMessage `json:"trait"`
		}
		if json.Unmarshal(bound.TraitBound, &tb) == nil {
			return renderResolvedPath(tb.Trait)
		}
	}
	return ""
}

// renderResolvedPath renders a resolved_path type.
func renderResolvedPath(raw json.RawMessage) string {
	var path struct {
		Path string          `json:"path"`
		Name string          `json:"name"`
		Args json.RawMessage `json:"args"`
	}
	if err := json.Unmarshal(raw, &path); err != nil {
		return ""
	}
	name := path.Path
	if name == "" {
		name = path.Name
	}
	return name + renderGenericArgs(path.Args)
}

// renderGenericArgs renders the generic arguments of a resolved path.
func renderGenericArgs(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	var args struct {
		AngleBracketed *struct {
			Args []json.RawMessage `json:"args"`
		} `json:"angle_bracketed"`
		Parenthesized *struct {
			Inputs []json.RawMessage `json:"inputs"`
			Output json.RawMessage   `json:"output"`
		} `json:"parenthesized"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return ""
	}
	if args.AngleBracketed != nil {
		parts := make([]string, 0, len(args.AngleBracketed.Args))
		for _, rawArg := range args.AngleBracketed.Args {
			var arg struct {
				Type     json.RawMessage `json:"type"`
				Lifetime string          `json:"lifetime"`
			}
			if json.Unmarshal(rawArg, &arg) != nil {
				continue
			}
			switch {
			case len(arg.Type) > 0:
				if rendered := renderRustType(arg.Type); rendered != "" {
					parts = append(parts, rendered)
				}
			case arg.Lifetime != "":
				parts = append(parts, arg.Lifetime)
			}
		}
		if len(parts) > 0 {
			return "<" + strings.Join(parts, ", ") + ">"
		}
	}
	if args.Parenthesized != nil {
		parts := make([]string, 0, len(args.Parenthesized.Inputs))
		for _, rawInput := range args.Parenthesized.Inputs {
			parts = append(parts, renderRustType(rawInput))
		}
		out := "(" + strings.Join(parts, ", ") + ")"
		if output := renderRustType(args.Parenthesized.Output); output != "" {
			out += " -> " + output
		}
		return out
	}
	return ""
}
