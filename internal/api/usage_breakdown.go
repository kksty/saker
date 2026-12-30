package api

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/ledger"
	"github.com/kksty/saker/internal/model"
)

type usageBucket struct {
	Runs             *int `json:"runs,omitempty"`
	Calls            *int `json:"calls,omitempty"`
	Input            *int `json:"input,omitempty"`
	Output           *int `json:"output,omitempty"`
	Total            *int `json:"total,omitempty"`
	UnknownUsageRuns int  `json:"unknown_usage_runs,omitempty"`
	MissingUsage     int  `json:"missing_usage,omitempty"`
	MissingTotals    int  `json:"missing_totals,omitempty"`
}

type usageTally struct {
	runs, calls, input, output, total        int
	unknownRuns, missingUsage, missingTotals int
	totalOnlyRuns                            int
	inputKnown, outputKnown                  bool
	totalKnown                               bool
	callsKnown                               bool
}

func (t *usageTally) addRun(run model.Run) {
	t.runs++
	t.calls += run.Usage.Requests
	t.missingUsage += run.Usage.Missing
	t.callsKnown = t.callsKnown || run.Usage.Requests > 0
	if run.Usage.Known {
		t.totalKnown, t.inputKnown, t.outputKnown = true, true, true
		t.input += run.Usage.InputTokens
		t.output += run.Usage.OutputTokens
		t.total += model.ReportedTokenTotal(run.Usage.TotalTokens, run.Usage.InputTokens, run.Usage.OutputTokens)
		return
	}
	t.unknownRuns++
	if run.Tokens > 0 {
		t.totalOnlyRuns++
		t.total += run.Tokens
		t.totalKnown = true
	}
}

func (t *usageTally) markEmptyMeasured() {
	if t.runs == 0 {
		t.totalKnown, t.inputKnown, t.outputKnown, t.callsKnown = true, true, true, true
	}
}

func sumTallies(parts ...usageTally) usageTally {
	out := usageTally{inputKnown: true, outputKnown: true, totalKnown: true, callsKnown: true}
	for _, p := range parts {
		out.runs += p.runs
		out.calls += p.calls
		out.input += p.input
		out.output += p.output
		out.total += p.total
		out.unknownRuns += p.unknownRuns
		out.missingUsage += p.missingUsage
		out.missingTotals += p.missingTotals
		out.inputKnown = out.inputKnown && p.inputKnown
		out.outputKnown = out.outputKnown && p.outputKnown
		out.totalKnown = out.totalKnown && p.totalKnown
		out.callsKnown = out.callsKnown && p.callsKnown
	}
	return out
}

func (t usageTally) bucket(includeRuns bool) usageBucket {
	out := usageBucket{
		UnknownUsageRuns: t.unknownRuns,
		MissingUsage:     t.missingUsage,
		MissingTotals:    t.missingTotals,
	}
	if includeRuns {
		runs := t.runs
		out.Runs = &runs
	}
	if t.callsKnown {
		calls := t.calls
		out.Calls = &calls
	}
	if t.totalKnown {
		total := t.total
		out.Total = &total
	}
	if t.inputKnown {
		input := t.input
		out.Input = &input
	}
	if t.outputKnown {
		output := t.output
		out.Output = &output
	}
	return out
}

type judgeUsageBreakdown struct {
	JEV   usageBucket `json:"jev"`
	LLM   usageBucket `json:"llm"`
	Total usageBucket `json:"total"`
}

type usageSources struct {
	RunUsage           string `json:"run_usage"`
	JudgeUsage         string `json:"judge_usage"`
	LedgerRuns         int    `json:"ledger_runs"`
	Journals           int    `json:"journals_scanned"`
	JudgeRows          int    `json:"judge_usage_rows"`
	UnreadableJournals int    `json:"unreadable_journals,omitempty"`
}

type usageBreakdownView struct {
	Commander     usageBucket         `json:"commander"`
	Executor      usageBucket         `json:"executor"`
	Support       usageBucket         `json:"support"`
	ExecutorTotal usageBucket         `json:"executor_total"`
	Judge         judgeUsageBreakdown `json:"judge"`
	Combined      usageBucket         `json:"combined"`
	All           usageBucket         `json:"all"`
	Sources       usageSources        `json:"sources"`
	Unavailable   []string            `json:"unavailable,omitempty"`
}

func (s *Server) usageBreakdown(w http.ResponseWriter, r *http.Request) {
	if s.Store == nil {
		writeErr(w, http.StatusInternalServerError, "项目账本未就绪，无法汇总 token")
		return
	}
	writeJSON(w, http.StatusOK, s.projectUsageBreakdown())
}

func (s *Server) projectUsageBreakdown() usageBreakdownView {
	view := usageBreakdownView{Sources: usageSources{
		RunUsage:   "ledger run rows",
		JudgeUsage: "runs/*.jsonl kind=judge_usage",
	}}
	var commander, direction, support usageTally
	runs := s.Store.Runs()
	view.Sources.LedgerRuns = len(runs)
	for _, run := range runs {
		switch run.Purpose {
		case "commander":
			commander.addRun(run)
		case "", "executor":
			direction.addRun(run)
		default:
			support.addRun(run)
		}
	}
	if len(runs) == 0 {
		commander = usageTally{}
		direction = usageTally{}
		support = usageTally{}
		view.Unavailable = append(view.Unavailable,
			"账本里没有 run：指挥官、执行者、复核/报告的 token 不可得（不是 0）")
	} else {
		commander.markEmptyMeasured()
		direction.markEmptyMeasured()
		support.markEmptyMeasured()
		totalOnly := commander.totalOnlyRuns + direction.totalOnlyRuns + support.totalOnlyRuns
		if totalOnly > 0 {
			view.Unavailable = append(view.Unavailable, fmt.Sprintf(
				"%d 次运行只记录了 token 总数，输入与输出明细未知", totalOnly))
		}
		if unknown := commander.unknownRuns + direction.unknownRuns + support.unknownRuns - totalOnly; unknown > 0 {
			view.Unavailable = append(view.Unavailable, fmt.Sprintf(
				"%d 个 run 没有上报 usage：token 未知", unknown))
		}
		if missing := commander.missingUsage + direction.missingUsage + support.missingUsage; missing > 0 {
			view.Unavailable = append(view.Unavailable, fmt.Sprintf(
				"%d 次模型调用缺少用量，已报告的 token 为观测小计", missing))
		}
	}

	judge := s.scanJudgeUsage()
	view.Sources.Journals = judge.journals
	view.Sources.JudgeRows = judge.rows
	view.Sources.UnreadableJournals = judge.unreadable
	view.Unavailable = append(view.Unavailable, judge.unavailable...)

	view.Commander = commander.bucket(true)
	view.Executor = direction.bucket(true)
	view.Support = support.bucket(true)
	executorTotal := sumTallies(direction, support)
	view.ExecutorTotal = executorTotal.bucket(true)
	combined := sumTallies(commander, executorTotal)
	view.Combined = combined.bucket(true)

	jevTotal := sumTallies(judge.jev)
	llmTotal := sumTallies(judge.llm)
	judgeTotal := sumTallies(judge.jev, judge.llm)
	view.Judge = judgeUsageBreakdown{
		JEV:   jevTotal.bucket(false),
		LLM:   llmTotal.bucket(false),
		Total: judgeTotal.bucket(false),
	}
	view.All = sumTallies(combined, judgeTotal).bucket(true)

	return view
}

type judgeScan struct {
	jev, llm      usageTally
	journals      int
	rows          int
	tokensSeen    bool
	unreadable    int
	unassigned    int
	missingTotals int
	unavailable   []string
}

func (s *Server) scanJudgeUsage() judgeScan {
	var scan judgeScan
	dir := filepath.Join(s.DataDir, "runs")
	ents, err := os.ReadDir(dir)
	if err != nil {
		scan.unavailable = append(scan.unavailable,
			"项目没有 run journal（runs/*.jsonl）：裁判 token 不可得（不是 0）")
		return scan
	}
	for _, ent := range ents {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".jsonl") || strings.HasSuffix(ent.Name(), ledger.AutoEvidenceManifestSuffix) {
			continue
		}
		f, err := os.Open(filepath.Join(dir, ent.Name()))
		if err != nil {
			scan.unreadable++
			continue
		}
		scan.journals++
		reader := bufio.NewReader(f)
		first := true
		for {
			line, readErr := reader.ReadString('\n')
			if trimmed := strings.TrimSpace(line); trimmed != "" {
				if first {
					first = false
					if journalFileVersion([]byte(trimmed)) != executor.JournalSchemaVersion {
						scan.unreadable++
						scan.unavailable = append(scan.unavailable,
							journalVersionRefusal(journalFileVersion([]byte(trimmed)))+"（"+ent.Name()+"）")
						break
					}
				}
				scan.scanLine(trimmed)
			}
			if readErr != nil {
				break
			}
		}
		_ = f.Close()
	}

	if scan.unassigned == 0 && scan.unreadable == 0 {
		for _, tally := range []*usageTally{&scan.jev, &scan.llm} {
			tally.callsKnown = scan.rows > 0
			if scan.tokensSeen && tally.calls == 0 {
				tally.totalKnown, tally.inputKnown, tally.outputKnown = true, true, true
			}
		}
	}
	if scan.unassigned > 0 {
		scan.unavailable = append(scan.unavailable, fmt.Sprintf(
			"%d 条 judge_usage 缺 judge/emitter 字段，无法归入 JEV 或 LLM，未计入裁判合计", scan.unassigned))
	}
	if scan.missingTotals > 0 {
		scan.unavailable = append(scan.unavailable, fmt.Sprintf(
			"%d 条 judge_usage 缺 total 字段，未计入裁判 total（input/output 仍按上报计）", scan.missingTotals))
	}
	if scan.unreadable > 0 {
		scan.unavailable = append(scan.unavailable, fmt.Sprintf(
			"%d 个 run journal 读不出来：裁判 token 可能缺失（当前合计是下界）", scan.unreadable))
	}
	switch {
	case scan.journals == 0:
		scan.unavailable = append(scan.unavailable,
			"项目没有 run journal（runs/*.jsonl）：裁判 token 不可得（不是 0）")
	case scan.rows == 0:
		scan.unavailable = append(scan.unavailable, fmt.Sprintf(
			"%d 个 run journal 里没有 judge_usage 事件（旧 journal 或裁判未参与）：裁判 token 不可得（不是 0）",
			scan.journals))
	case !scan.tokensSeen:
		scan.unavailable = append(scan.unavailable,
			"judge_usage 事件没有携带 token 数字：裁判 token 不可得（不是 0）")
	}
	return scan
}

func (scan *judgeScan) scanLine(line string) {
	var row struct {
		Kind    string `json:"kind"`
		Judge   string `json:"judge"`
		Emitter string `json:"emitter"`
		Input   *int   `json:"input"`
		Output  *int   `json:"output"`
		Total   *int   `json:"total"`
	}
	if err := json.Unmarshal([]byte(line), &row); err != nil {
		return
	}
	if row.Kind != executor.KindJudgeUsage {
		return
	}
	scan.rows++
	judge := row.Judge
	if judge == "" {
		judge = executor.JudgeOf(row.Emitter)
	}
	var tally *usageTally
	switch judge {
	case executor.JudgeJEV:
		tally = &scan.jev
	case executor.JudgeLLM:
		tally = &scan.llm
	default:
		scan.unassigned++
		return
	}
	tally.calls++
	tally.callsKnown = true
	if row.Input != nil {
		tally.input += *row.Input
		tally.inputKnown = true
	}
	if row.Output != nil {
		tally.output += *row.Output
		tally.outputKnown = true
	}
	if row.Total != nil {
		tally.total += *row.Total
		tally.totalKnown = true
	} else {
		scan.missingTotals++
		tally.missingTotals++
	}
	scan.tokensSeen = scan.tokensSeen || row.Input != nil || row.Output != nil || row.Total != nil
}
