package retrieval

import (
	"testing"

	"github.com/kksty/saker/internal/model"
)

func TestGraphNodeKeepsParentWhenIntentIsTrimmedToFitBudget(t *testing.T) {
	in := model.Intent{
		ID:             "in_child",
		ParentIntentID: "in_parent",
		Title:          "子意图",
		Description:    "说明足够长以触发预算裁剪",
	}
	node, _ := graphNode("intent:"+in.ID, in, 32, false)
	got, ok := node.(model.Intent)
	if !ok || got.ParentIntentID != in.ParentIntentID {
		t.Fatalf("trimmed graph intent lost parent: %+v", node)
	}
}
