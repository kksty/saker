package state

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestLoadReturnsTemplateWhenMissing(t *testing.T) {
	f := New(filepath.Join(t.TempDir(), "state.md"))
	got, err := f.Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"# 目标与证据进度", "# 判断与结论", "# 待验证线索", "# 已排除",
		"# 活跃意图与停放", "# 下一个动作",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("template missing %q", want)
		}
	}
	for _, unwanted := range []string{"最近决策", "当前假设", "已确认的事实与结论", "环境 / 凭据 / 关键接口"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("template still asks for %q: %q", unwanted, got)
		}
	}
}

func TestSaveThenLoad(t *testing.T) {
	f := New(filepath.Join(t.TempDir(), "sub", "state.md"))
	if err := f.Save("# 当前假设\n- 多租户隔离缺陷\n"); err != nil {
		t.Fatal(err)
	}
	got, err := f.Load()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "多租户") {
		t.Fatalf("roundtrip lost content: %q", got)
	}
}

func TestAppendAndClear(t *testing.T) {
	f := New(filepath.Join(t.TempDir(), "state.md"))
	if err := f.Append("- 第一条"); err != nil {
		t.Fatal(err)
	}
	if err := f.Append("- 第二条\n"); err != nil {
		t.Fatal(err)
	}
	got, err := f.Current()
	if err != nil {
		t.Fatal(err)
	}
	if got != "- 第一条\n- 第二条\n" {
		t.Fatalf("append = %q", got)
	}
	if err := f.Clear(); err != nil {
		t.Fatal(err)
	}
	if got, err := f.Current(); err != nil || got != "" {
		t.Fatalf("clear = %q, %v", got, err)
	}
}

func TestAppendDoesNotCopyTheTemplate(t *testing.T) {
	f := New(filepath.Join(t.TempDir(), "state.md"))
	if err := f.Append("- only this"); err != nil {
		t.Fatal(err)
	}
	got, err := f.Current()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "# 当前假设") || !strings.Contains(got, "only this") {
		t.Fatalf("append started from template: %q", got)
	}
}

func TestConcurrentAppendLosesNothing(t *testing.T) {
	f := New(filepath.Join(t.TempDir(), "state.md"))
	const n = 20
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if err := f.Append(fmt.Sprintf("- line %02d", i)); err != nil {
				t.Errorf("append: %v", err)
			}
		}(i)
	}
	wg.Wait()
	got, err := f.Current()
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < n; i++ {
		if !strings.Contains(got, fmt.Sprintf("- line %02d", i)) {
			t.Fatalf("append %02d lost: %q", i, got)
		}
	}
}
