//go:build ios || android

package main

import (
	"shioji/internal/domain"
	"testing"
)

func TestPluginProfile(t *testing.T) {
	in := domain.APIConfiguration{PluginID: "provider", Endpoint: "manual", Credential: "secret", Model: "m"}
	out := mobilePluginAPI(in)
	if out.Credential != "" || out.Endpoint != "" || out.Model != "m" || out.PluginID != "provider" {
		t.Fatal("unexpected API fields")
	}
	in.PluginID = ""
	if mobilePluginAPI(in) != in {
		t.Fatal("manual API changed")
	}
}
