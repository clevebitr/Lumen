package database_test

import (
	"path/filepath"
	"strings"
	"testing"

	"org.dpdns.clevebitr/lumen/shared/database"
	"org.dpdns.clevebitr/lumen/shared/filesystem"
)

type sample struct {
	Version int      `json:"version"`
	Sites   []string `json:"sites"`
}

func TestSnapshotRoundTrip(t *testing.T) {
	root, err := filesystem.New(t.TempDir())
	if err != nil {
		t.Fatalf("filesystem.New 失败: %v", err)
	}
	defer root.Close()

	want := sample{Version: 2, Sites: []string{"a", "b"}}
	if err := database.SaveJSON(root, "config.json", want); err != nil {
		t.Fatalf("SaveJSON 失败: %v", err)
	}

	var got sample
	if err := database.LoadJSON(root, "config.json", &got); err != nil {
		t.Fatalf("LoadJSON 失败: %v", err)
	}
	if got.Version != want.Version || strings.Join(got.Sites, ",") != "a,b" {
		t.Fatalf("读回内容不符: %+v", got)
	}
}

func TestSnapshotOverwrites(t *testing.T) {
	root, err := filesystem.New(t.TempDir())
	if err != nil {
		t.Fatalf("filesystem.New 失败: %v", err)
	}
	defer root.Close()

	if err := database.SaveJSON(root, "config.json", sample{Version: 1}); err != nil {
		t.Fatalf("首次 SaveJSON 失败: %v", err)
	}
	if err := database.SaveJSON(root, "config.json", sample{Version: 3}); err != nil {
		t.Fatalf("覆盖 SaveJSON 失败: %v", err)
	}

	var got sample
	if err := database.LoadJSON(root, "config.json", &got); err != nil {
		t.Fatalf("LoadJSON 失败: %v", err)
	}
	if got.Version != 3 {
		t.Fatalf("应读到新版本，得到 %d", got.Version)
	}
}

func TestSnapshotLivesInDBDir(t *testing.T) {
	root, err := filesystem.New(t.TempDir())
	if err != nil {
		t.Fatalf("filesystem.New 失败: %v", err)
	}
	defer root.Close()

	if err := database.SaveJSON(root, "config.json", sample{Version: 1}); err != nil {
		t.Fatalf("SaveJSON 失败: %v", err)
	}

	if _, err := root.Stat(filepath.Join(filesystem.DirDB, "config.json")); err != nil {
		t.Fatalf("快照应位于 db 目录: %v", err)
	}
}

func TestLoadMissingSnapshot(t *testing.T) {
	root, err := filesystem.New(t.TempDir())
	if err != nil {
		t.Fatalf("filesystem.New 失败: %v", err)
	}
	defer root.Close()

	var got sample
	if err := database.LoadJSON(root, "absent.json", &got); err == nil {
		t.Fatal("读取不存在的快照应报错")
	}
}

func TestLoadInvalidSnapshot(t *testing.T) {
	root, err := filesystem.New(t.TempDir())
	if err != nil {
		t.Fatalf("filesystem.New 失败: %v", err)
	}
	defer root.Close()

	if err := root.WriteFile(filepath.Join(filesystem.DirDB, "broken.json"), []byte("{"), 0o644); err != nil {
		t.Fatalf("预置坏文件失败: %v", err)
	}

	var got sample
	if err := database.LoadJSON(root, "broken.json", &got); err == nil {
		t.Fatal("解析坏 JSON 应报错")
	}
}

func TestSnapshotRejectsNilRoot(t *testing.T) {
	if err := database.SaveJSON(nil, "config.json", sample{}); err == nil {
		t.Fatal("SaveJSON 应拒绝空根目录")
	}
	var got sample
	if err := database.LoadJSON(nil, "config.json", &got); err == nil {
		t.Fatal("LoadJSON 应拒绝空根目录")
	}
}
