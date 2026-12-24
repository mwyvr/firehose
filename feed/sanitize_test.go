package feed

import "testing"

func TestCodeKeepsOnlyItsLanguageClass(t *testing.T) {
	cases := map[string]string{
		"language-go":              ` class="language-go"`,
		"hljs language-go":         ` class="language-go"`,
		"language-go line-numbers": ` class="language-go"`,
		"  lang-py  ":              ` class="lang-py"`,
		"hljs":                     "",
		"":                         "",
		"hljs language-&quot;&gt;": "",
	}
	for class, want := range cases {
		got, _ := sanitize(`<pre><code class="`+class+`">x</code></pre>`, "https://x.example/", nil)
		if got != "<pre><code"+want+">x</code></pre>" {
			t.Errorf("class %q: got %s", class, got)
		}
	}
}
