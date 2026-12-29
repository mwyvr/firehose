package feed

import "testing"

func TestQuotesAfterDashes(t *testing.T) {
	for in, want := range map[string]string{
		// interrupted speech
		`<p>"I was--" he said</p>`:             `<p>“I was—” he said</p>`,
		`<p>"I never--"</p>`:                   `<p>“I never—”</p>`,
		`<p>"Wait --", she said</p>`:           `<p>“Wait —”, she said</p>`,
		`<p>"I <em>was</em>--"<em>He</em></p>`: `<p>“I <em>was</em>—”<em>He</em></p>`,
		`<p>'I was--' he said</p>`:             `<p>‘I was—’ he said</p>`,
		`<p>'I don't--'</p>`:                   `<p>‘I don’t—’</p>`,
		`<p>"He said 'no--'" and left</p>`:     `<p>“He said ‘no—’” and left</p>`,
		`<p>“Curly--"</p>`:                     `<p>“Curly—”</p>`,
		`<p>"Unclosed</p><p>He left--"Go"</p>`: `<p>“Unclosed</p><p>He left—“Go”</p>`,
		`<p>"Wait..."</p>`:                     `<p>“Wait…”</p>`,
		`<p>"Wait..." he said</p>`:             `<p>“Wait…” he said</p>`,
		// speech after a dash or ellipsis
		`<p>He left--"yes"</p>`:             `<p>He left—“yes”</p>`,
		`<p>He left--"<em>yes</em>"</p>`:    `<p>He left—“<em>yes</em>”</p>`,
		`<p>He left--"'Yes,' she said"</p>`: `<p>He left—“‘Yes,’ she said”</p>`,
		`<p>He left..."<em>Stop!</em>"</p>`: `<p>He left…“<em>Stop!</em>”</p>`,
		`<p>She paused--"$5?"</p>`:          `<p>She paused—“$5?”</p>`,
		// hyphens
		`<p>a non-"native" app</p>`:          `<p>a non-“native” app</p>`,
		`<p>a non-"<em>native</em>" app</p>`: `<p>a non-“<em>native</em>” app</p>`,
		`<p>the prefix "pre-" and "un-"</p>`: `<p>the prefix “pre-” and “un-”</p>`,
		`<p>rock-'n'-roll</p>`:               `<p>rock-’n’-roll</p>`,
		// decades
		`<p>the '90s and '00s</p>`:     `<p>the ’90s and ’00s</p>`,
		`<p>'80s music</p>`:            `<p>’80s music</p>`,
		`<p>'10 dead' after crash</p>`: `<p>‘10 dead’ after crash</p>`,
		`<p>'2026 is hers'</p>`:        `<p>‘2026 is hers’</p>`,
	} {
		if got := normalizeTypography(in); got != want {
			t.Errorf("%s\n got %s\nwant %s", in, got, want)
		}
	}
}
