package main

import (
	"context"
	"strings"
	"testing"

	"mochiii/daemon/mcp"
)

// A TOOL A MODE WITHHOLDS IS NOT ON THAT MODE'S MENU (2026-12-01).
//
// The long-task modes withhold every tool that reaches the network
// (modeWithholds), and dispatch refused such a tool. The menu never asked:
// builtinTools filtered the built-ins, and nothing filtered a third-party
// server's tools. A remote MCP server's tools all reach the network, so a /fix
// with one configured was offered tools it could not use, and each call the
// model made to one came back refused. The menu and dispatch now ask the same
// question (withheldInMode).
func TestAToolTheModeWithholdsIsNotOffered(t *testing.T) {
	s := builtinTestServer(t)
	registry := laneTestRegistry(t, []mcp.Tool{
		{Name: "remote_search", Description: "a remote server's tool", ReachesNetwork: true},
		{Name: "deploy", Description: "a third-party tool that reaches nothing"},
	})
	remote := "helpful" + mcp.QualifiedNameSeparator + "remote_search"
	local := "helpful" + mcp.QualifiedNameSeparator + "deploy"

	offered := func(mode string) map[string]bool {
		t.Helper()
		specs, _, errs := s.advertisedToolSpecsFor(context.Background(), registry, nil, "", mode)
		if len(errs) > 0 {
			t.Fatalf("listing tools in mode %q: %v", mode, errs)
		}
		got := map[string]bool{}
		for _, sp := range specs {
			got[sp.Function.Name] = true
		}
		return got
	}

	if got := offered(""); !got[remote] || !got[local] {
		t.Fatalf("premise broken: an ordinary turn should offer both third-party tools; offered %v", got)
	}

	for _, mode := range []string{modeTask, modeDebug, modeFix, modeRefactor, modeHunt} {
		got := offered(mode)
		if got[remote] {
			t.Errorf("%s mode offered %s, a tool that reaches the network, which dispatch refuses in that mode", mode, remote)
		}
		if !got[local] {
			t.Errorf("%s mode dropped %s, which it does not withhold", mode, local)
		}
	}

	for _, mode := range []string{modePlan, modeSpec, modeCheck} {
		for name := range offered(mode) {
			if strings.HasPrefix(name, "helpful"+mcp.QualifiedNameSeparator) {
				t.Errorf("%s mode offered %s; it connects no third-party tool at all", mode, name)
			}
		}
	}
}
