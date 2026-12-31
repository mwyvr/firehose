package feed

import (
	"strings"
	"testing"
)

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

func TestStripTopLevel(t *testing.T) {
	const raw = `<h3>H</h3><p>body</p><p>appeared first</p>`
	for _, sel := range []string{"p:last-child", "p:last-of-type", "p + p"} {
		strip, _ := compileStrip([]string{sel})
		if got, _ := sanitize(raw, "https://x.example/", strip); strings.Contains(got, "appeared") || !strings.Contains(got, "body") {
			t.Errorf("%s: %q", sel, got)
		}
	}
	strip, _ := compileStrip([]string{"div > p", "body p"})
	if got, _ := sanitize(raw, "https://x.example/", strip); got != raw {
		t.Errorf("wrapper leaked into matching: %q", got)
	}
}

func TestTrackingPixelDropped(t *testing.T) {
	got, _ := sanitize(`<p>hi<img src="https://t.example/p.gif" width="1" height="1"></p><img src="https://t.example/q.gif" width="0" height="0">`+
		`<img src="https://x.example/rule.png" width="600" height="1">`, "https://x.example/", nil)
	if strings.Contains(got, "t.example") || !strings.Contains(got, "rule.png") {
		t.Errorf("%q", got)
	}
}

func TestImageSizes(t *testing.T) {
	for size, kept := range map[string]bool{
		"0": false, "1": false, "01": false, "1px": false, " 1px ": false,
		"2": true, "10": true, "100%": true, "1%": true, "1.5": true, "": true, "auto": true,
	} {
		got, _ := sanitize(`<img src="https://t.example/p.gif" width="`+size+`" height="`+size+`">`, "", nil)
		if strings.Contains(got, "<img") != kept {
			t.Errorf("size %q: kept = %v, want %v", size, !kept, kept)
		}
	}
}

func TestBlankImagesDropped(t *testing.T) {
	for _, blank := range []string{`<img src="">`, `<img src=" " alt="x">`, `<img data-src="/lazy.jpg">`, `<img src="#">`, `<img src=" #top ">`} {
		clean, _ := sanitize(`<p>`+blank+`text <img src="/real.jpg"></p>`, "https://x.example/story", nil)
		if got := firstImgSrc(clean); got != "https://x.example/real.jpg" || strings.Count(clean, "<img") != 1 {
			t.Errorf("%s: lead %q in %s", blank, got, clean)
		}
	}
}

func TestStrayPercentInAddress(t *testing.T) {
	got, _ := sanitize(`<a href="/100%-off">a</a><a href="https://y.example/5%">b</a><a href="/a%20b">c</a>`, "https://x.example/", nil)
	for _, want := range []string{"https://x.example/100%25-off", "https://y.example/5%25", "https://x.example/a%20b"} {
		if !strings.Contains(got, `href="`+want+`"`) {
			t.Errorf("no %s in %s", want, got)
		}
	}
}

func TestWordPressCreditDropped(t *testing.T) {
	for in, want := range map[string]string{
		`<p>Story.</p><p>The post <a href="https://x.example/1">Title</a> appeared first on <a href="https://x.example">X</a>.</p>`: `<p>Story.</p>`,
		`<p>The post Title appeared first on X.</p>`:                 ``,
		`<p>The post office appeared first in 1886.</p>`:             `<p>The post office appeared first in 1886.</p>`,
		`<p>It says "The post Title appeared first on X" there.</p>`: `<p>It says &#34;The post Title appeared first on X&#34; there.</p>`,
	} {
		if got, _ := sanitize(in, "https://x.example/", nil); got != want {
			t.Errorf("%s: got %s", in, got)
		}
	}
}
