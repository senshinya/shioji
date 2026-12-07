package ui

import (
	"sync"
	"testing"
)

func TestSessionMigrationModalProgressConcurrentSafety(t *testing.T) {
	modal := &sessionMigrationModalState{}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := range 200 {
			if i%2 == 0 {
				modal.setProgress("正在跨设备导出与交接会话…")
			} else {
				modal.setProgress("正在目标设备导入附件…")
			}
		}
	}()
	go func() {
		defer wg.Done()
		for range 200 {
			_ = modal.progress()
		}
	}()
	wg.Wait()
	if modal.progress() == "" {
		t.Fatal("expected non-empty final progress")
	}
}

func TestAskSideChatWithoutControllerSettlesInsteadOfStickingBusy(t *testing.T) {
	v := &View{}
	v.askSideChat("sess-1", "why did this fail?")
	st := v.sideChatFor("sess-1")
	if st.Busy {
		t.Fatal("askSideChat without controller left st.Busy stuck true")
	}
	if len(st.Entries) != 1 || st.Entries[0].Pending || st.Entries[0].Error == "" {
		t.Fatalf("expected settled error entry, got %+v", st.Entries)
	}
}
