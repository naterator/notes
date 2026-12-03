package notebook

import (
	"strings"
	"testing"
)

func BenchmarkReadMetadata(b *testing.B) {
	body := []byte("# Meeting notes\n\nTags: #team #project\n\n" + strings.Repeat("Discussion with #engineering about the release.\n\n", 60))
	for _, shared := range []bool{false, true} {
		name := "separate"
		if shared {
			name = "shared"
		}
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				var title string
				var tags []string
				if shared {
					title, tags = readMetadata(body)
				} else {
					title, tags = Title(body, "meeting.md"), Tags(body)
				}
				if title != "Meeting notes" || len(tags) != 3 {
					b.Fatal(title, tags)
				}
			}
		})
	}
}
