package prometheus

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
)

// The queries are built from these, so that a value can never end its string and
// become part of the expression.

// Equal matches a label against exactly this value.
func Equal(label, value string) string {
	return label + "=" + strconv.Quote(value)
}

// NotEqual matches every value of a label but this one.
func NotEqual(label, value string) string {
	return label + "!=" + strconv.Quote(value)
}

// AnyOf matches a label against exactly one of these values.
func AnyOf(label string, values []string) string {
	quoted := make([]string, len(values))
	for i, v := range values {
		quoted[i] = regexp.QuoteMeta(v)
	}
	return label + "=~" + strconv.Quote(strings.Join(quoted, "|"))
}

// matcher is one label matcher at the start of a selector, with the comma or end
// that follows it.
var matcher = regexp.MustCompile(`^\s*([a-zA-Z_][a-zA-Z0-9_]*)\s*(=~|!~|!=|=)\s*("(?:[^"\\]|\\.)*")\s*(,|$)`)

// ParseSelector reads label matchers such as `job="pve",site!="b"`, with or
// without braces around them, and returns them without.
func ParseSelector(s string) (string, error) {
	rest := strings.TrimSpace(s)
	if inner, ok := strings.CutPrefix(rest, "{"); ok {
		if rest, ok = strings.CutSuffix(inner, "}"); !ok {
			return "", errors.New("selector has no closing brace")
		}
	}
	var out []string
	for strings.TrimSpace(rest) != "" {
		m := matcher.FindStringSubmatch(rest)
		if m == nil {
			return "", errors.New(`selector must be label matchers such as job="pve", with values in double quotes`)
		}
		label, op, quoted := m[1], m[2], m[3]
		value, err := strconv.Unquote(quoted)
		if err != nil {
			return "", errors.New("selector has a value that is not a valid string")
		}
		if label == "__name__" {
			return "", errors.New("selector must not match __name__")
		}
		if op == "=~" || op == "!~" {
			if _, err := regexp.Compile(value); err != nil {
				return "", errors.New("selector has an invalid regular expression")
			}
		}
		out = append(out, label+op+quoted)
		rest = rest[len(m[0]):]
	}
	return strings.Join(out, ","), nil
}
