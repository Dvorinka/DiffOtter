package policy

import "testing"

func FuzzParsePolicy(f *testing.F) {
	f.Add([]byte(`{"schemaVersion":1,"failOn":"warning","suppressions":[{"category":"secret","path":"docs/*","reason":"fixture"}]}`))
	f.Add([]byte(`{}`))
	f.Add([]byte(`{"schemaVersion":1,"unknownKey":true}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		p, err := Parse(data)
		if err == nil && p != nil {
			_ = p.Revision()
			_ = p.EffectiveFailOn()
			_, _ = p.Match("secret", "docs/a.md")
		}
	})
}
