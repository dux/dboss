// Package preview renders the app file of a PR copy from the parent's own file at the copy's
// commit. It only computes; ops runs the deploy.
package preview

import (
	"strings"

	"gopkg.in/yaml.v3"

	"dboss/internal/config"
)

// RefVar is the one variable a copy's values can use: the copy's label, the pull request number
// (`12`) or `c` plus 8 hex of the commit (`c1a2b3c4d`). Both are safe in a hostname and an
// identifier as they are.
const RefVar = "PR_REF"

const header = "# Written by dboss pr-deploy from this checkout's app file; every deploy rewrites it.\n"

// copyDrops are the keys a copy never keeps: its hooks (a copy changes only through pr-deploy),
// the operator-machine keys and the branch pin (the copy sits on its own pr-<label> branch).
var copyDrops = []string{"hooks", "server", "deploy", "branch"}

// Render turns the checkout's app file into the copy's own: `_prod` and then `_pr` values applied,
// $PR_REF expanded everywhere, copyDrops removed and the copy made deletable, which pr-close and a
// redeploy need.
func Render(data []byte, label string) ([]byte, error) {
	document, err := config.PRProfile(data)
	if err != nil {
		return nil, err
	}
	for _, key := range copyDrops {
		delete(document, key)
	}
	document["deletable"] = true
	out, err := yaml.Marshal(expandValue(document, label))
	if err != nil {
		return nil, err
	}
	return append([]byte(header), out...), nil
}

func expandValue(value any, label string) any {
	switch v := value.(type) {
	case string:
		return expand(v, label)
	case []any:
		for i, item := range v {
			v[i] = expandValue(item, label)
		}
		return v
	case map[string]any:
		for key, item := range v {
			v[key] = expandValue(item, label)
		}
		return v
	default:
		return value
	}
}

// expand replaces $PR_REF and ${PR_REF} with label. Any other $NAME stays as written, so the
// config's own environment expansion and the shell still see it.
func expand(s, label string) string {
	if !strings.Contains(s, "$") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] != '$' {
			b.WriteByte(s[i])
			i++
			continue
		}
		if rest, ok := strings.CutPrefix(s[i+1:], "{"+RefVar+"}"); ok {
			b.WriteString(label)
			i = len(s) - len(rest)
			continue
		}
		j := i + 1
		for j < len(s) && isVarByte(s[j]) {
			j++
		}
		if s[i+1:j] == RefVar {
			b.WriteString(label)
		} else {
			b.WriteString(s[i:j])
		}
		i = j
	}
	return b.String()
}

func isVarByte(c byte) bool {
	return c == '_' || (c >= '0' && c <= '9') || (c >= 'A' && c <= 'Z')
}
