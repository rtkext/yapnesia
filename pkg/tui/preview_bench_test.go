package tui

import (
	"strconv"
	"testing"
)

func BenchmarkPreviewRefreshBlocks(b *testing.B) {
	blocks := make([]Block, 0, 192)
	for i := range 64 {
		turn := strconv.Itoa(i)
		blocks = append(blocks,
			Block{Kind: BlockUser, Body: "What changed in module " + turn + "?"},
			Block{Kind: BlockTool, Label: "go test", Body: "ok\texample.test/module" + turn},
			Block{Kind: BlockAgent, Body: "## Changes in module " + turn + "\n\n" +
				"- Updated [the implementation](./module" + turn + "/main.go).\n" +
				"- Ran `go test` to check the result.\n\n" +
				"```go\nfunc enabled() bool { return true }\n```"},
		)
	}
	last := &blocks[len(blocks)-1]
	replies := [2]string{last.Body, last.Body + "\n\nAll checks passed."}
	p := NewPreview()
	p.Resize(80, 24)
	p.SetBlocks(blocks)
	b.ReportAllocs()
	for i := 1; b.Loop(); i++ {
		last.Body = replies[i%len(replies)]
		p.RefreshBlocks(blocks)
	}
}
