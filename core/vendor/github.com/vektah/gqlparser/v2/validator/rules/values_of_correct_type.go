package rules

import (
	"github.com/vektah/gqlparser/v2/ast"
	//nolint:staticcheck // Validator rules each use dot imports for convenience.
	. "github.com/vektah/gqlparser/v2/validator/core"
	"github.com/vektah/gqlparser/v2/validator/internal/literal"
)

// ruleFuncValuesOfCorrectType checks every argument value and variable default in the document
// once, from its root, against the type it is given for.
func ruleFuncValuesOfCorrectType(observers *Events, addError AddErrFunc, disableSuggestion bool) {
	suggest := !disableSuggestion
	checkArguments := func(schema *ast.Schema, defs ast.ArgumentDefinitionList, args ast.ArgumentList) {
		for _, arg := range args {
			if def := defs.ForName(arg.Name); def != nil {
				literal.Check(schema, def.Type, arg.Value, suggest, addError)
			}
		}
	}

	observers.OnField(func(walker *Walker, field *ast.Field) {
		if field.Definition != nil {
			checkArguments(walker.Schema, field.Definition.Arguments, field.Arguments)
		}
	})
	observers.OnDirective(func(walker *Walker, directive *ast.Directive) {
		if directive.Definition != nil {
			checkArguments(walker.Schema, directive.Definition.Arguments, directive.Arguments)
		}
	})
	observers.OnVariable(func(walker *Walker, variable *ast.VariableDefinition) {
		if variable.DefaultValue != nil {
			literal.Check(
				walker.Schema,
				variable.Type,
				variable.DefaultValue,
				suggest,
				addError,
			)
		}
	})
}

var ValuesOfCorrectTypeRule = Rule{
	Name: "ValuesOfCorrectType",
	RuleFunc: func(observers *Events, addError AddErrFunc) {
		ruleFuncValuesOfCorrectType(observers, addError, false)
	},
}

var ValuesOfCorrectTypeRuleWithoutSuggestions = Rule{
	Name: "ValuesOfCorrectTypeWithoutSuggestions",
	RuleFunc: func(observers *Events, addError AddErrFunc) {
		ruleFuncValuesOfCorrectType(observers, addError, true)
	},
}
