package main

import (
	"slices"
	"testing"
)

func TestPullChoosesModelsForEachServer(t *testing.T) {
	local := ollamaServer{name: "ollama", models: []string{"gemma3:4b", "qwen3:8b"}}
	gpu := ollamaServer{name: "gpu-box", models: []string{"llama4:70b"}}
	cases := []struct {
		server ollamaServer
		names  []string
		want   []string
	}{
		{local, nil, []string{"gemma3:4b", "qwen3:8b"}},
		{local, []string{"gemma3:4b", "ollama/gemma3:4b", "gpu-box/x"}, []string{"gemma3:4b"}},
		{gpu, []string{"gemma3:4b", "gpu-box/x"}, []string{"x"}},
		{local, []string{"hf.co/org/model:q4"}, []string{"hf.co/org/model:q4"}},
	}
	for _, c := range cases {
		if got := c.server.wanted(c.names, []string{"ollama", "gpu-box"}); !slices.Equal(got, c.want) {
			t.Errorf("%s.wanted(%v) = %v, want %v", c.server.name, c.names, got, c.want)
		}
	}
}
