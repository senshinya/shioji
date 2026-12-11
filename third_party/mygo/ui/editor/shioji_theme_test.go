package editor

import (
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestExplicitDiffBackgroundsPreserveSemanticColors(t *testing.T) {
	theme := Theme{
		Background:        style.Hex("#ffffff"),
		Added:             style.Hex("#45634f"),
		Deleted:           style.Hex("#90564f"),
		AddedBackground:   style.Hex("#f0f5f1"),
		DeletedBackground: style.Hex("#faf1ef"),
	}
	colors := theme.diff(false)
	if colors.addedLine != theme.AddedBackground || colors.addedGutter != theme.AddedBackground || colors.deletedLine != theme.DeletedBackground || colors.deletedGutter != theme.DeletedBackground {
		t.Fatal("explicit diff fills were mixed")
	}
	if colors.added != theme.Added || colors.deleted != theme.Deleted {
		t.Fatal("fill override changed semantic foregrounds")
	}
}

func TestAdaptiveDiffBackgroundsResolvePerTheme(t *testing.T) {
	lightAdd, darkAdd := style.Hex("#f0f5f1"), style.Hex("#1a2b1e")
	lightDel, darkDel := style.Hex("#faf1ef"), style.Hex("#2b1a1a")
	theme := Theme{
		AddedBackground:   style.LightDark(lightAdd, darkAdd),
		DeletedBackground: style.LightDark(lightDel, darkDel),
	}
	light := theme.resolve(ui.LightTheme()).diff(false)
	if light.addedLine != lightAdd || light.addedGutter != lightAdd || light.deletedLine != lightDel || light.deletedGutter != lightDel {
		t.Fatalf("light adaptive diff backgrounds did not resolve: %+v", light)
	}
	dark := theme.resolve(ui.DarkTheme()).diff(true)
	if dark.addedLine != darkAdd || dark.addedGutter != darkAdd || dark.deletedLine != darkDel || dark.deletedGutter != darkDel {
		t.Fatalf("dark adaptive diff backgrounds did not resolve: %+v", dark)
	}
}
