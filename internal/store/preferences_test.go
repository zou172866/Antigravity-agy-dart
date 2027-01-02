package store

import (
	"agy-dart/internal/config"
	"slices"
	"testing"
)

func TestDashboardPurgeRollback(t *testing.T) {
	db := openTestDB(t)
	if _, err := db.RecordModifiedFile("current", []string{"keep.ts"}, "", "edit"); err != nil {
		t.Fatal(err)
	}
	ref, err := db.IndexContent(IndexInput{SessionID: "current", Label: "keep", Content: "SURVIVES"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.raw.Exec("CREATE TRIGGER refuse BEFORE DELETE ON session_checkpoints BEGIN SELECT RAISE(ABORT,'stop'); END"); err != nil {
		t.Fatal(err)
	}
	for _, scope := range []PurgeScope{PurgeSession, PurgeApp, PurgeAll} {
		err = db.Update(t.Context(), func(tx *Tx) error {
			_, err := tx.Purge(PurgeSpec{Scope: scope, SessionID: "current", SinceTs: 1})
			return err
		})
		if err == nil {
			t.Fatal("purge succeeded despite abort", scope)
		}
		w, err := db.ChunkWindow(ChunkWindowQuery{SourceID: ref.SourceID, SessionID: "current", Scope: "session"})
		if err != nil || w == nil || len(w.Chunks) == 0 {
			t.Fatalf("%s partial delete %v %v", scope, w, err)
		}
	}
}

func TestDashboardPreferencePriority(t *testing.T) {
	db := openTestDB(t)
	env := config.MapEnv{HomeDir: t.TempDir(), CwdDir: t.TempDir(), Vars: map[string]string{}}
	cfg := config.Load(env)
	check := func(want int) {
		t.Helper()
		p, e := db.Preferences("mine", cfg)
		if e != nil || p.Config.MaxReadBytes != want {
			t.Fatalf("want %d got %d err=%v", want, p.Config.MaxReadBytes, e)
		}
	}
	check(cfg.MaxReadBytes)
	if err := db.SavePreference("all", "cutoff", 16384); err != nil {
		t.Fatal(err)
	}
	check(16384)
	if err := db.SavePreference("app", "cutoff", 8192); err != nil {
		t.Fatal(err)
	}
	check(8192)
	if err := db.SavePreference("mine", "cutoff", 4096); err != nil {
		t.Fatal(err)
	}
	check(4096)
	env.Vars["AGY_DART_MAX_READ_BYTES"] = "22000"
	cfg = config.Load(env)
	check(22000)
	if err := SetMeta(db.Q, KeyAutoUpdateInstall(), AutoUpdateInstall{Version: "1.2.3"}); err != nil {
		t.Fatal(err)
	}
	p, e := db.Preferences("mine", cfg)
	if e != nil || p.Config.AutoUpdateInstall {
		t.Fatal("install receipt is not consent", e)
	}
	if err := db.SavePreference("all", "auto_update:install", true); err != nil {
		t.Fatal(err)
	}
	old, ok, err := GetMeta(db.Q, KeyAutoUpdateInstall())
	if err != nil || !ok || old.Version != "1.2.3" {
		t.Fatal("lost legacy receipt", old, err)
	}
	p, e = db.Preferences("mine", cfg)
	if e != nil || !p.Config.AutoUpdateInstall {
		t.Fatal("lost preference", e)
	}
}

func TestPreferencesDefaultExemptCategoriesAndReset(t *testing.T) {
	db := openTestDB(t)
	env := config.MapEnv{HomeDir: t.TempDir(), CwdDir: t.TempDir(), Vars: map[string]string{}}
	cfg := config.Load(env)

	wantDefault := []string{"images", "documents", "models3d", "music", "video", "archives"}

	p, err := db.Preferences("mine", cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(p.Categories, wantDefault) {
		t.Fatalf("default Categories = %v, want %v", p.Categories, wantDefault)
	}
	if !slices.Contains(p.Config.ExemptExtensions, ".png") || !slices.Contains(p.Config.ExemptExtensions, ".zip") {
		t.Fatalf("default ExemptExtensions missing expected media/archive exts: %v", p.Config.ExemptExtensions)
	}
	if slices.Contains(p.Config.ExemptExtensions, ".go") {
		t.Fatalf("default ExemptExtensions must not include code category (.go): %v", p.Config.ExemptExtensions)
	}

	// Explicitly disabling all categories must persist as empty, not snap back to defaults.
	for _, cat := range wantDefault {
		cur, err := db.Preferences("mine", cfg)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.SetExemptions("mine", cur, "toggleCategory", cat); err != nil {
			t.Fatal(err)
		}
	}
	pEmpty, err := db.Preferences("mine", cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(pEmpty.Categories) != 0 {
		t.Fatalf("explicitly disabled Categories = %v, want []", pEmpty.Categories)
	}

	// Add a custom extension then reset: must restore default 6 categories and clear custom.
	if err := db.SetExemptions("mine", pEmpty, "add", ".custom"); err != nil {
		t.Fatal(err)
	}
	pCustom, err := db.Preferences("mine", cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SetExemptions("mine", pCustom, "reset", ""); err != nil {
		t.Fatal(err)
	}
	pReset, err := db.Preferences("mine", cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(pReset.Categories, wantDefault) || len(pReset.Custom) != 0 {
		t.Fatalf("after reset: Categories=%v Custom=%v, want %v and []", pReset.Categories, pReset.Custom, wantDefault)
	}
}
