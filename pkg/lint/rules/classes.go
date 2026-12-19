package rules

import (
	"fmt"

	"github.com/sjsone/bhaus-util/pkg/analysis"
	"github.com/sjsone/bhaus-util/pkg/ast"
)

func ruleDuplicateImplements(c *context) []Diagnostic {
	var out []Diagnostic
	for _, declaration := range c.file.Decls {
		class, ok := declaration.(*ast.ClassDecl)
		if !ok {
			continue
		}
		seen := make(map[string]bool)
		for _, target := range class.Implements {
			name, key := target.String(), target.String()
			if reference := c.referenceAt(target, analysis.RefImplements); reference != nil && reference.Sym != nil {
				key = reference.Sym.URI + "\x00" + reference.Sym.FullName
			}
			if seen[key] {
				out = append(out, Diagnostic{
					URI: c.uri, Span: target.Span(), Severity: Warning, Rule: "duplicate-implements",
					Message: fmt.Sprintf("protocol %q appears more than once in the IMPLEMENTS list", name),
				})
			}
			seen[key] = true
		}
	}
	return out
}

func (c *context) classFor(target *ast.QualifiedName, kind analysis.RefKind) (*ast.ClassDecl, *analysis.Symbol) {
	reference := c.referenceAt(target, kind)
	if reference == nil || reference.Sym == nil {
		return nil, nil
	}
	class, _ := reference.Sym.Decl.(*ast.ClassDecl)
	return class, reference.Sym
}

func ruleInvalidInheritance(c *context) []Diagnostic {
	var out []Diagnostic
	for _, declaration := range c.file.Decls {
		class, ok := declaration.(*ast.ClassDecl)
		if !ok || class.Extends == nil {
			continue
		}
		reference := c.referenceAt(class.Extends, analysis.RefExtends)
		if reference == nil || reference.Sym == nil {
			continue
		}
		if reference.Sym.Kind != analysis.KindClass && reference.Sym.Kind != analysis.KindExtern {
			out = append(out, Diagnostic{
				URI: c.uri, Span: class.Extends.Span(), Severity: Error, Rule: "invalid-inheritance",
				Message: fmt.Sprintf("class %q cannot extend %s %q", class.Name.String(), reference.Sym.Kind, reference.Sym.FullName),
			})
			continue
		}
		if reference.Sym.Kind == analysis.KindClass && c.inheritanceReaches(reference.Sym.Decl.(*ast.ClassDecl), class, make(map[*ast.ClassDecl]bool)) {
			out = append(out, Diagnostic{
				URI: c.uri, Span: class.Extends.Span(), Severity: Error, Rule: "invalid-inheritance",
				Message: fmt.Sprintf("extending %q creates an inheritance cycle", class.Extends.String()),
			})
		}
	}
	return out
}

func (c *context) inheritanceReaches(current, wanted *ast.ClassDecl, seen map[*ast.ClassDecl]bool) bool {
	if current == wanted {
		return true
	}
	if current == nil || current.Extends == nil || seen[current] {
		return false
	}
	seen[current] = true
	parent, _ := c.classFor(current.Extends, analysis.RefExtends)
	return c.inheritanceReaches(parent, wanted, seen)
}

func ruleInvalidConformance(c *context) []Diagnostic {
	var out []Diagnostic
	for _, declaration := range c.file.Decls {
		class, ok := declaration.(*ast.ClassDecl)
		if !ok {
			continue
		}
		for _, target := range class.Implements {
			reference := c.referenceAt(target, analysis.RefImplements)
			if reference == nil || reference.Sym == nil {
				continue
			}
			if reference.Sym.Kind == analysis.KindProtocol || reference.Sym.Kind == analysis.KindExtern {
				continue
			}
			out = append(out, Diagnostic{
				URI: c.uri, Span: target.Span(), Severity: Error, Rule: "invalid-conformance",
				Message: fmt.Sprintf("class %q cannot implement %s %q", class.Name.String(), reference.Sym.Kind, reference.Sym.FullName),
			})
		}
	}
	return out
}

func ruleProtocolConformance(c *context) []Diagnostic {
	var out []Diagnostic
	for _, declaration := range c.file.Decls {
		class, ok := declaration.(*ast.ClassDecl)
		if !ok {
			continue
		}
		available := c.classMembers(class, make(map[*ast.ClassDecl]bool))
		checkedProtocols := make(map[ast.Node]bool)
		for _, target := range class.Implements {
			reference := c.referenceAt(target, analysis.RefImplements)
			if reference == nil || reference.Sym == nil || reference.Sym.Kind != analysis.KindProtocol {
				continue
			}
			if checkedProtocols[reference.Sym.Decl] {
				continue
			}
			checkedProtocols[reference.Sym.Decl] = true
			protocol := reference.Sym.Decl.(*ast.ProtocolDecl)
			for _, required := range protocol.Members {
				name := memberName(required)
				var sameName []ast.ClassMember
				for _, candidate := range available {
					if memberName(candidate) == name {
						sameName = append(sameName, candidate)
					}
				}
				compatible := false
				for _, candidate := range sameName {
					if memberCompatible(required, candidate) {
						compatible = true
						break
					}
				}
				if compatible {
					continue
				}
				problem := "omits required member"
				if len(sameName) > 0 {
					problem = "provides an incompatible signature for"
				}
				out = append(out, Diagnostic{
					URI: c.uri, Span: target.Span(), Severity: Error, Rule: "protocol-conformance",
					Message: fmt.Sprintf("class %q %s %q from protocol %q", class.Name.String(), problem, name, protocol.Name.String()),
				})
			}
		}
	}
	return out
}

func (c *context) classMembers(class *ast.ClassDecl, seen map[*ast.ClassDecl]bool) []ast.ClassMember {
	if class == nil || seen[class] {
		return nil
	}
	seen[class] = true
	out := append([]ast.ClassMember(nil), class.Members...)
	if class.Extends != nil {
		parent, _ := c.classFor(class.Extends, analysis.RefExtends)
		out = append(out, c.classMembers(parent, seen)...)
	}
	return out
}

func ruleOverride(c *context) []Diagnostic {
	var out []Diagnostic
	for _, declaration := range c.file.Decls {
		class, ok := declaration.(*ast.ClassDecl)
		if !ok {
			continue
		}
		inherited, unknownExternal := c.inheritedMethods(class)
		for _, member := range class.Members {
			method, ok := member.(*ast.MethodMember)
			if !ok {
				continue
			}
			matchingName := false
			matchingSignature := false
			for _, parentMethod := range inherited {
				if parentMethod.Name.Name != method.Name.Name {
					continue
				}
				matchingName = true
				if methodSignatureEqual(method, parentMethod) {
					matchingSignature = true
				}
			}
			if !method.Override && matchingName {
				out = append(out, Diagnostic{
					URI: c.uri, Span: method.Name.Span(), Severity: Error, Rule: "override",
					Message: fmt.Sprintf("inherited method %q is redeclared without OVERRIDE", method.Name.Name),
				})
			}
			if method.Override && !matchingSignature && !unknownExternal {
				out = append(out, Diagnostic{
					URI: c.uri, Span: method.Name.Span(), Severity: Error, Rule: "override",
					Message: fmt.Sprintf("OVERRIDE method %q does not match an inherited method", method.Name.Name),
				})
			}
		}
	}
	return out
}

func (c *context) inheritedMethods(class *ast.ClassDecl) ([]*ast.MethodMember, bool) {
	var methods []*ast.MethodMember
	seen := make(map[*ast.ClassDecl]bool)
	current := class
	unknownExternal := false
	for current != nil && current.Extends != nil && !seen[current] {
		seen[current] = true
		reference := c.referenceAt(current.Extends, analysis.RefExtends)
		if reference == nil || reference.Sym == nil {
			break
		}
		if reference.Sym.Kind == analysis.KindExtern {
			unknownExternal = true
			break
		}
		parent, ok := reference.Sym.Decl.(*ast.ClassDecl)
		if !ok {
			break
		}
		for _, member := range parent.Members {
			if method, ok := member.(*ast.MethodMember); ok {
				methods = append(methods, method)
			}
		}
		current = parent
	}
	return methods, unknownExternal
}

func memberName(member any) string {
	switch member := member.(type) {
	case *ast.PropertyMember:
		return member.Name.Name
	case *ast.MethodMember:
		return member.Name.Name
	}
	return ""
}

func memberCompatible(required ast.ProtocolMember, candidate ast.ClassMember) bool {
	switch required := required.(type) {
	case *ast.PropertyMember:
		candidate, ok := candidate.(*ast.PropertyMember)
		return ok && typeEqual(required.Type, candidate.Type)
	case *ast.MethodMember:
		candidate, ok := candidate.(*ast.MethodMember)
		return ok && methodSignatureEqual(required, candidate)
	}
	return false
}

func methodSignatureEqual(left, right *ast.MethodMember) bool {
	if left.Name.Name != right.Name.Name || len(left.Params) != len(right.Params) || !typeEqual(left.ReturnType, right.ReturnType) {
		return false
	}
	for i := range left.Params {
		if !parameterEqual(left.Params[i], right.Params[i]) {
			return false
		}
	}
	return true
}

func parameterEqual(left, right *ast.Parameter) bool {
	if !typeEqual(left.Type, right.Type) {
		return false
	}
	leftName, rightName := "", ""
	if left.Name != nil {
		leftName = left.Name.Name
	}
	if right.Name != nil {
		rightName = right.Name.Name
	}
	return leftName == rightName
}
