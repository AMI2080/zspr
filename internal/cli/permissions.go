package cli

import (
	"fmt"
	"slices"
	"strings"

	"github.com/AMI2080/zspr/internal/request"
)

var scopeActions = []string{"READ", "CREATE", "UPDATE", "DELETE"}

// describeScopes shows scopes such as ZohoSprints.items.READ as a table with a
// row for each part of Zoho Sprints. It lists the other scopes below the table.
func describeScopes(scopes []string) string {
	var parts, others []string
	allowed := map[string]bool{} // Such as "items.READ".
	width := len("PART")
	for _, scope := range scopes {
		name, ok := strings.CutPrefix(scope, "ZohoSprints.")
		part, action, _ := strings.Cut(name, ".")
		known := action == "ALL" || slices.Contains(scopeActions, action)
		switch {
		case request.CheckToken(scope) != nil:
			others = append(others, fmt.Sprintf("%q", scope)) // It came from a server, so keep it off the terminal as it is.
			continue
		case !ok || part == "" || !known:
			others = append(others, scope)
			continue
		}
		if !slices.Contains(parts, part) {
			parts = append(parts, part)
			width = max(width, len(part))
		}
		allowed[name] = true
	}

	var lines []string
	row := func(part string, cell func(action string) string) {
		line := fmt.Sprintf("%-*s", width, part)
		for _, action := range scopeActions {
			line += fmt.Sprintf("   %-6s", cell(action))
		}
		lines = append(lines, strings.TrimRight(line, " "))
	}
	if len(parts) > 0 {
		row("PART", func(action string) string { return action })
	}
	for _, part := range parts {
		row(part, func(action string) string {
			if allowed[part+"."+action] || allowed[part+".ALL"] {
				return "yes"
			}
			return "-"
		})
	}
	return labelled("Permissions:", lines) + labelled("Other scopes:", others)
}

// labelled puts the label before the first line and aligns the rest with it.
func labelled(label string, lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	return fmt.Sprintf("%-15s", label) + strings.Join(lines, "\n"+strings.Repeat(" ", 15)) + "\n"
}
