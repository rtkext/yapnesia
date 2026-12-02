package main

import (
	"git.p.rtsl.onl/backend-platform/common/flagsobfs"
	"os"
)

func main() {
	g := flagsobfs.Generator{
		Analyzer: flagsobfs.ObfuscationAnalyzer{},
		Obfuscator: flagsobfs.XorObfuscator{
			Overrides: flagsobfs.EnvOverrideProvider{},
		},
		Renderer: flagsobfs.GoSourceRenderer{},
	}

	root, _ := os.Getwd()
	if err := g.ProcessDir(root); err != nil {
		panic(err)
	}
}
