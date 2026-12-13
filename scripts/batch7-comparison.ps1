#requires -Version 7
<#
Batch 7 comparison runner.

Runs the following isolated comparisons:

  readstyle  three fixed read styles on one synthetic document sample
  storage    fixed-scale SQLite read/snapshot/search cost + 80/20 workload
  recovery   VACUUM INTO backup/reopen + injected write failure + restart
  address    Saker-side address/restart samples (existing Go tests)
  router     isolated Router field-conflict experiment on the local harness fork
  bench      the same Go benchmarks, for allocation and ns/op numbers

Nothing here starts a Saker instance, connects to a real Hub or model, or reads
real project data. Every store test uses a t.TempDir() ledger with synthetic
rows. The router section runs `go test -overlay` inside the harness checkout:
the overlay test file lives in a temp directory, no file in that checkout is
created or modified, and it is skipped when the checkout is not present.

Examples:
  pwsh -File scripts/batch7-comparison.ps1 -Section readstyle,storage,recovery
  pwsh -File scripts/batch7-comparison.ps1 -Section readstyle -Scale 4000
  pwsh -File scripts/batch7-comparison.ps1 -Section router -HarnessDir D:\code\cyber-harness
  pwsh -File scripts/batch7-comparison.ps1 -Section address
#>
param(
    # Comma-separated sections: all, readstyle, storage, recovery, address,
    # router, bench.
    [string]$Section = 'all',

    # Background document count for the read-style sample (default 500).
    # Pass 0 to keep the default, or 4000 for the larger sample.
    [int]$Scale = 0,

    # Local cyber-harness fork checkout. Defaults to $env:SAKER_HARNESS_SRC or
    # D:\code\cyber-harness. Only read and `go test -overlay` are used there.
    [string]$HarnessDir = '',

    [string]$Go = 'go'
)

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$validSections = @('all', 'readstyle', 'storage', 'recovery', 'address', 'router', 'bench')
$requested = $Section -split '[,\s]+' | Where-Object { $_ }
foreach ($name in $requested) {
    if ($validSections -notcontains $name) {
        throw "unknown section '$name' (choose from $($validSections -join ', '))"
    }
}
$sections = if ($requested -contains 'all') {
    @('readstyle', 'storage', 'recovery', 'address', 'bench', 'router')
} else {
    $requested
}

function Write-Section([string]$title) {
    Write-Host ''
    Write-Host "== $title ==" -ForegroundColor Cyan
}

function Invoke-Go([string]$label, [string[]]$arguments) {
    Write-Section $label
    Write-Host "$Go $($arguments -join ' ')"
    & $Go @arguments
    if ($LASTEXITCODE -ne 0) {
        throw "$label failed with exit code $LASTEXITCODE"
    }
}

function Get-HarnessDir {
    $candidates = @()
    if ($HarnessDir) { $candidates += $HarnessDir }
    if ($env:SAKER_HARNESS_SRC) { $candidates += $env:SAKER_HARNESS_SRC }
    $candidates += 'D:\code\cyber-harness'
    foreach ($candidate in $candidates) {
        if ($candidate -and (Test-Path (Join-Path $candidate 'exts/inbox/routing.go'))) {
            return (Resolve-Path $candidate).Path
        }
    }
    return ''
}

# The overlay test body. It is written into a temp directory and supplied to
# `go test -overlay`; the harness checkout itself is never written to.
$routerOverlayTest = @'
package inbox

// TEMPORARY overlay test for the batch 7 comparison record. It is passed to
// `go test -overlay` from a temp directory and is not part of the checkout.

import (
	"context"
	"errors"
	"strings"
	"testing"

	mailbox "github.com/chainreactors/cyber/agent/inbox"
)

func batch7Receipt(id string, meta mailbox.Metadata) *Receipt {
	msg := mailbox.NewUserMessage("synthetic envelope")
	msg.Message.Id = id
	msg.Meta = meta
	return &Receipt{ID: id, message: msg, key: [4]string{"user", "sender", "source", id}}
}

func TestBatch7OverlayTaskIDBlocksSessionRoute(t *testing.T) {
	store, err := openActiveStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.close() }()
	delivered := 0
	router := &Router{
		targets:  map[string]target{"s1": {ID: "s1", Name: "worker", deliver: func(context.Context, mailbox.Message) error { delivered++; return nil }}},
		receipts: map[[4]string]*Receipt{},
	}
	router.active = &activeRuntime{extension: &Extension{router: router}, store: store}

	// Control: only the session address is present, and routing to s1 succeeds.
	control := batch7Receipt("m-control", mailbox.Metadata{MessageID: "m-control", TargetSessionID: "s1"})
	if _, err := store.admit(control, 8); err != nil {
		t.Fatal(err)
	}
	tool := &routing{router: router, receipt: control, failed: map[string]error{}}
	if _, err := tool.ExecuteTool(context.Background(), "inbox_route", `{"session_id":"s1"}`); err != nil {
		t.Fatalf("control route: %v", err)
	}
	if delivered != 1 {
		t.Fatalf("control delivered=%d", delivered)
	}
	t.Logf("control: session_id=s1 admitted, error=nil")

	// Conflict: the IOA envelope also carries target.task_id=in_doc (a Saker
	// intent id). The Active router reads it as its own task id, so a session
	// destination is refused.
	conflict := batch7Receipt("m-conflict", mailbox.Metadata{MessageID: "m-conflict", TargetSessionID: "s1", TaskID: "in_doc"})
	if _, err := store.admit(conflict, 8); err != nil {
		t.Fatal(err)
	}
	blocked := &routing{router: router, receipt: conflict, failed: map[string]error{}}
	_, sessionErr := blocked.ExecuteTool(context.Background(), "inbox_route", `{"session_id":"s1"}`)
	if sessionErr == nil || !strings.Contains(sessionErr.Error(), `message is addressed to task "in_doc"`) {
		t.Fatalf("conflict route error = %v, want addressed-to-task", sessionErr)
	}
	t.Logf("conflict: session_id=s1 rejected: %v", sessionErr)

	// The other destination the router might choose also fails, because the
	// Active store has no task named in_doc.
	tool = &routing{router: router, receipt: conflict, failed: map[string]error{}}
	_, taskErr := tool.ExecuteTool(context.Background(), "inbox_route", `{"task_id":"in_doc"}`)
	if taskErr == nil {
		t.Fatal("task_id=in_doc unexpectedly routed")
	}
	t.Logf("conflict: task_id=in_doc rejected: %v", taskErr)

	// A failed route is stored as pending with exponential backoff, which is why
	// a caller only observes a timeout.
	firstErr := errors.New(`message is addressed to task "in_doc"`)
	secondErr := errors.New(`task in_doc does not exist`)
	if err := store.routeDone(conflict, nil, nil, firstErr); err != nil {
		t.Fatal(err)
	}
	if err := store.routeDone(conflict, nil, nil, secondErr); err != nil {
		t.Fatal(err)
	}
	key := messageKey(conflict.key)
	var state, problem string
	var attempts int
	if err := store.db.QueryRow("SELECT state,error FROM messages WHERE key=?", key).Scan(&state, &problem); err != nil {
		t.Fatal(err)
	}
	if err := store.db.QueryRow("SELECT attempts FROM retries WHERE message_key=?", key).Scan(&attempts); err != nil {
		t.Fatal(err)
	}
	t.Logf("stored after two failures: state=%s attempts=%d last_error=%s", state, attempts, problem)
	if state != "pending" || attempts != 2 {
		t.Fatalf("unexpected stored state: state=%s attempts=%d", state, attempts)
	}
}
'@

function Invoke-ReadStyle {
    $env:SAKER_BATCH7 = '1'
    if ($Scale -gt 0) { $env:SAKER_BATCH7_SCALE = "$Scale" }
    else { Remove-Item Env:SAKER_BATCH7_SCALE -ErrorAction SilentlyContinue }
    try {
        Invoke-Go 'read-style sample: complete history / on-demand / current view + change hint' @(
            'test', './internal/store', '-run', '^TestBatch7ReadStyleComparison$', '-v', '-count=1'
        )
    } finally {
        Remove-Item Env:SAKER_BATCH7 -ErrorAction SilentlyContinue
        Remove-Item Env:SAKER_BATCH7_SCALE -ErrorAction SilentlyContinue
    }
}

function Invoke-Storage {
    $env:SAKER_BATCH7 = '1'
    try {
        Invoke-Go 'SQLite read/snapshot/search cost and 80/20 workload' @(
            'test', './internal/store', '-run', '^TestBatch7Storage(ReadCost|Concurrency)$', '-v', '-count=1'
        )
    } finally {
        Remove-Item Env:SAKER_BATCH7 -ErrorAction SilentlyContinue
    }
}

function Invoke-Recovery {
    $env:SAKER_BATCH7 = '1'
    try {
        Invoke-Go 'backup/reopen/restart and injected write failure' @(
            'test', './internal/store', '-run', '^TestBatch7StorageRecovery$', '-v', '-count=1'
        )
    } finally {
        Remove-Item Env:SAKER_BATCH7 -ErrorAction SilentlyContinue
    }
}

function Invoke-Address {
    Invoke-Go 'Saker-side address samples (IOA projection and send-time fields, native inbox)' @(
        'test', './cmd/saker', '-run',
        '^(TestPostMessageResolvesLiveSessionOrSentinel|TestProjectionAttributesProxiedSendersAndFallbackTargets|TestNativeInboxReturnsOnlySavedMailForTheParticipantAfterTheCursor|TestProjectIOAIncludesNativeMessagesAcrossRestartWithoutRedelivery|TestProjectedMessageDetailLinesUpAddressRunsAndInputRecords)$',
        '-v', '-count=1'
    )
    Invoke-Go 'Saker-side stop/restart reconciliation samples' @(
        'test', './internal/lifecycle', '-run',
        '^(TestRecoverSettlesOrphanRunsAndConsumesTheRestartFlagOnce|TestBeginShutdownSealsAdmissionAndCancelsEverything|TestStaleRunCannotCancelOrSettleANewerHolder)$',
        '-v', '-count=1'
    )
}

function Invoke-Router {
    $harness = Get-HarnessDir
    if (-not $harness) {
        Write-Section 'router field-conflict experiment'
        Write-Warning 'local cyber-harness checkout not found; the router experiment was NOT run.'
        Write-Host 'Set -HarnessDir or $env:SAKER_HARNESS_SRC to a checkout of saker/fixes@db2ac2c2.'
        return
    }
    Write-Section 'router field-conflict experiment (isolated, overlay test)'
    Push-Location $harness
    try {
        $head = (& git rev-parse HEAD).Trim()
        Write-Host "harness=$harness head=$head branch=$(& git branch --show-current)"
        if (-not $head.StartsWith('db2ac2c2')) {
            Write-Warning "checkout is not the recorded fork db2ac2c2; source shape may differ."
        }
        Write-Host 'read-only source evidence:'
        Select-String -Path 'exts/ioa/client/ioa.go' -Pattern 'TargetSessionID: target, Space: msg.SpaceID, TaskID: envelope.Target.TaskID' |
            ForEach-Object { "  exts/ioa/client/ioa.go:$($_.LineNumber): $($_.Line.Trim())" }
        Select-String -Path 'exts/inbox/routing.go' -Pattern 'message is addressed to task|TargetSessionID; required != ""' |
            ForEach-Object { "  exts/inbox/routing.go:$($_.LineNumber): $($_.Line.Trim())" }
        Select-String -Path 'exts/inbox/store.go' -Pattern 'state, detail = "pending", problem.Error' |
            ForEach-Object { "  exts/inbox/store.go:$($_.LineNumber): $($_.Line.Trim())" }

        $work = Join-Path ([IO.Path]::GetTempPath()) ('saker-batch7-router-' + [guid]::NewGuid().ToString('N'))
        New-Item -ItemType Directory -Force -Path $work | Out-Null
        try {
            $testFile = Join-Path $work 'overlay_test.go'
            $overlayFile = Join-Path $work 'overlay.json'
            Set-Content -Path $testFile -Value $routerOverlayTest -Encoding utf8
            $virtual = Join-Path $harness 'exts/inbox/zz_batch7_overlay_test.go'
            @{ Replace = @{ $virtual = $testFile } } | ConvertTo-Json -Depth 4 |
                Set-Content -Path $overlayFile -Encoding utf8
            & $Go test "-overlay=$overlayFile" -mod=readonly ./exts/inbox -run '^TestBatch7OverlayTaskIDBlocksSessionRoute$' -v -count=1
            if ($LASTEXITCODE -ne 0) { throw "router overlay experiment failed with exit code $LASTEXITCODE" }
        } finally {
            Remove-Item -Recurse -Force $work -ErrorAction SilentlyContinue
        }
        $dirty = @(git status --porcelain)
        if ($dirty.Count -eq 0) { Write-Host 'harness working tree after experiment: clean (no files written)' }
        else { Write-Warning "harness working tree already had changes; this script wrote none: $($dirty.Count) entries" }
    } finally {
        Pop-Location
    }
}

Push-Location $root
try {
    Write-Section 'environment'
    & $Go version
    Write-Host "cwd=$root processors=$([Environment]::ProcessorCount) started=$(Get-Date -Format o)"
    foreach ($name in $sections) {
        switch ($name) {
            'readstyle' { Invoke-ReadStyle }
            'storage' { Invoke-Storage }
            'recovery' { Invoke-Recovery }
            'address' { Invoke-Address }
            'bench' {
                Invoke-Go 'batch7 benchmarks (ns/op, B/op, allocs/op)' @(
                    'test', './internal/store', '-run', '^$', '-bench', 'BenchmarkBatch7', '-benchtime=1s', '-count=1'
                )
            }
            'router' { Invoke-Router }
        }
    }
    Write-Section 'done'
} finally {
    Pop-Location
}
