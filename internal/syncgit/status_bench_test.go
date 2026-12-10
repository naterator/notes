package syncgit

import (
	"strconv"
	"strings"
	"testing"
)

func BenchmarkConsumeNULLargeStatus(b *testing.B) {
	var source strings.Builder
	for i := 0; i < 2000; i++ {
		source.WriteString("?? note-")
		source.WriteString(strconv.Itoa(i))
		source.WriteString(".md\x00")
	}
	raw := source.String()
	b.ReportAllocs()
	b.SetBytes(int64(len(raw)))
	for i := 0; i < b.N; i++ {
		data := []byte(raw)
		count := 0
		for len(data) > 0 {
			entry, ok := consumeNUL(&data)
			if !ok || len(entry) < 4 {
				b.Fatal("malformed benchmark status")
			}
			count++
		}
		if count != 2000 {
			b.Fatalf("parsed %d records", count)
		}
	}
}
