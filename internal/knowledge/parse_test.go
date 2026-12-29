package knowledge

import "testing"

func TestParse(t *testing.T) {
	for _, tc := range []struct {
		filename, input, want string
		wantErr               bool
	}{
		{"notes.txt", "\tHello, 世界！\nمرحبا\u3000", "Hello, 世界！\nمرحبا", false},
		{"readme.md", "\n# Title\n\n**bold**  \n", "# Title\n\n**bold**", false},
		{"guide.markdown", "- one\n- two", "- one\n- two", false},
		{"release.v2.Md", " résumé ", "résumé", false},
		{"blank.TXT", " \r\n\t", "", false}, // Empty documents are rejected by the upload handler.
		{"empty.txt", "", "", false},
		{"invalid.md", "a\xffb", "", true},
		{"report.txt.pdf", "plain text", "", true},
		{"README", "plain text", "", true},
	} {
		t.Run(tc.filename, func(t *testing.T) {
			got, err := Parse(tc.filename, []byte(tc.input))
			if (err != nil) != tc.wantErr || got != tc.want {
				t.Errorf("Parse() = %q, %v, want %q, error=%t", got, err, tc.want, tc.wantErr)
			}
		})
	}
}
