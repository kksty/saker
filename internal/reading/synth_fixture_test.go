package reading

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

type synthFixtureMaterial struct {
	ID      string `json:"id"`
	Sample  string `json:"sample"`
	Title   string `json:"title"`
	Source  string `json:"source"`
	Version string `json:"version"`
	Text    string `json:"text"`
}

type synthFixture struct {
	Arms              []string                          `json:"arms"`
	SummaryConditions []string                          `json:"summary_conditions"`
	Repeats           int                               `json:"repeats"`
	BaseMaterials     map[string]synthFixtureMaterial   `json:"base_materials"`
	Originals         []synthFixtureMaterial            `json:"originals"`
	Judgments         map[string][]synthFixtureMaterial `json:"judgments"`
	ReviewUpdates     []synthFixtureMaterial            `json:"review_updates"`
	Samples           []struct {
		ID string `json:"id"`
	} `json:"samples"`
}

func synthMaterialIDs(materials []MaterialView) []string {
	out := make([]string, 0, len(materials))
	for _, material := range materials {
		out = append(out, material.ID)
	}
	return out
}

func synthReverse(in []synthFixtureMaterial) []synthFixtureMaterial {
	out := make([]synthFixtureMaterial, len(in))
	for i := range in {
		out[len(in)-1-i] = in[i]
	}
	return out
}

func synthFilter(in []synthFixtureMaterial, sample string) []synthFixtureMaterial {
	out := []synthFixtureMaterial{}
	for _, item := range in {
		if item.Sample == sample {
			out = append(out, item)
		}
	}
	return out
}

func TestSyntheticFixtureVisibilityMatchesReadingOperations(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "eval", "reading", "fixtures", "independent-reading.json"))
	if err != nil {
		t.Fatalf("读取合成夹具失败：%v", err)
	}
	var fx synthFixture
	if err := json.Unmarshal(raw, &fx); err != nil {
		t.Fatalf("解析合成夹具失败：%v", err)
	}
	if len(fx.Arms) != 2 || len(fx.SummaryConditions) != 3 || len(fx.Samples) != 3 || fx.Repeats != 2 {
		t.Fatalf("合成夹具形状发生变化：arms=%v conditions=%v samples=%d repeats=%d", fx.Arms, fx.SummaryConditions, len(fx.Samples), fx.Repeats)
	}
	baseOrder := []string{"task", "constraints", "authorization", "intent"}
	baseCategories := map[string]Category{
		"task": CategoryTask, "constraints": CategoryConstraints,
		"authorization": CategoryAuthorization, "intent": CategoryIntent,
	}
	base := make([]Material, 0, len(baseOrder))
	for i, id := range baseOrder {
		row, ok := fx.BaseMaterials[id]
		if !ok {
			t.Fatalf("合成夹具缺少 base_materials.%s", id)
		}
		base = append(base, Material{
			ID: id, Category: baseCategories[id], Title: row.Title, Source: row.Source,
			Version: row.Version, Text: row.Text, Order: (i + 1) * 10, State: StateVisible,
		})
	}
	for _, condition := range fx.SummaryConditions {
		for _, arm := range fx.Arms {
			if arm != "originals_first" && arm != "judgments_first" {
				t.Fatalf("未知实验臂：%s", arm)
			}
			for _, sample := range fx.Samples {
				originals := synthFilter(fx.Originals, sample.ID)
				judgments := synthFilter(fx.Judgments[condition], sample.ID)
				updates := synthFilter(fx.ReviewUpdates, sample.ID)
				for repeat := 0; repeat < fx.Repeats; repeat++ {
					orig := append([]synthFixtureMaterial{}, originals...)
					judg := append([]synthFixtureMaterial{}, judgments...)
					if repeat%2 == 1 {
						orig = synthReverse(orig)
						judg = synthReverse(judg)
					}
					mats := append([]Material{}, base...)
					for i, item := range orig {
						mats = append(mats, Material{
							ID: item.ID, Category: CategoryOriginal, Title: item.Title, Source: item.Source,
							Version: item.Version, Text: item.Text, Order: 100 + i*10, State: StateVisible,
						})
					}
					for i, item := range judg {
						mats = append(mats, Material{
							ID: item.ID, Category: CategoryJudgment, Title: item.Title, Source: item.Source,
							Version: item.Version, Text: item.Text, Order: 500 + i*10, State: StateVisible, Author: "synthetic",
						})
					}
					view := ViewOriginals
					if arm == "judgments_first" {
						view = ViewJudgments
					}
					now := baseTime.Add(time.Duration(repeat+1) * time.Minute)
					s := NewSession("rd_synth0001", StartSpec{Reader: "synthetic", Materials: mats, View: view}, now)
					initial := BuildView(s, now)
					wantInitial := append([]string{}, baseOrder...)
					if arm == "judgments_first" {
						for _, item := range judg {
							wantInitial = append(wantInitial, item.ID)
						}
					}
					for _, item := range orig {
						wantInitial = append(wantInitial, item.ID)
					}
					gotInitial := synthMaterialIDs(initial.Materials)
					if !reflect.DeepEqual(gotInitial, wantInitial) {
						t.Fatalf("%s/%s/%s/repeat%d 初答可见顺序 = %v，夹具口径 = %v", sample.ID, condition, arm, repeat+1, gotInitial, wantInitial)
					}
					gotDisplayed := make([]string, 0, len(initial.Displays))
					for _, display := range initial.Displays {
						gotDisplayed = append(gotDisplayed, display.MaterialID)
					}
					if !reflect.DeepEqual(gotDisplayed, wantInitial) {
						t.Fatalf("%s/%s/%s/repeat%d 首次展示顺序 = %v，期望 %v", sample.ID, condition, arm, repeat+1, gotDisplayed, wantInitial)
					}
					wantDeferred := 0
					if arm == "originals_first" {
						wantDeferred = len(judg)
					}
					if initial.DeferredJudgmentCount != wantDeferred {
						t.Fatalf("%s/%s/%s/repeat%d 暂缓判断 = %d，期望 %d", sample.ID, condition, arm, repeat+1, initial.DeferredJudgmentCount, wantDeferred)
					}

					reviewMats := append([]Material{}, mats...)
					maxOrder := 0
					for _, m := range reviewMats {
						if m.Order > maxOrder {
							maxOrder = m.Order
						}
					}
					for _, item := range updates {
						maxOrder += 10
						reviewMats = append(reviewMats, Material{
							ID: item.ID, Category: CategoryCorrection, Title: item.Title, Source: item.Source,
							Version: item.Version, Text: item.Text, Order: maxOrder, State: StateVisible,
						})
					}
					s.Materials = reviewMats
					reviewAt := now.Add(time.Minute)
					if arm == "originals_first" {
						if err := s.Reveal(ViewJudgments, nil, reviewAt); err != nil {
							t.Fatalf("复核展开判断失败：%v", err)
						}
					} else {
						s.RecordVisible(reviewAt, "refresh")
					}
					review := BuildView(s, reviewAt)
					if review.DeferredJudgmentCount != 0 {
						t.Fatalf("%s/%s/%s/repeat%d 复核后仍暂缓 %d 条判断", sample.ID, condition, arm, repeat+1, review.DeferredJudgmentCount)
					}
					gotSet := map[string]bool{}
					for _, material := range review.Materials {
						gotSet[material.ID] = true
					}
					wantSet := map[string]bool{}
					for _, id := range baseOrder {
						wantSet[id] = true
					}
					for _, item := range orig {
						wantSet[item.ID] = true
					}
					for _, item := range judg {
						wantSet[item.ID] = true
					}
					for _, item := range updates {
						wantSet[item.ID] = true
					}
					if !reflect.DeepEqual(gotSet, wantSet) {
						t.Fatalf("%s/%s/%s/repeat%d 复核可见集合 = %v，期望 %v", sample.ID, condition, arm, repeat+1, gotSet, wantSet)
					}
					for _, item := range updates {
						found := false
						for _, material := range review.Materials {
							if material.ID == item.ID && material.Category == CategoryCorrection {
								found = true
							}
						}
						if !found {
							t.Fatalf("%s/%s/%s 复核缺少更正 %s", sample.ID, condition, arm, item.ID)
						}
					}
				}
			}
		}
	}
}
