"""Offline, finite, explicit-state checks. No project files or services are opened.

Each state is a tuple. Edges are (event, successor). The edge predicate
encodes a safety obligation independently of the generator. A goal is a
recoverable checkpoint: AG EF goal, not eventual progress on every run.
"""
from collections import defaultdict, deque
from dataclasses import dataclass
from itertools import product
from typing import Callable


@dataclass(frozen=True)
class Spec:
    name: str
    start: tuple
    edges: Callable
    safe: Callable
    goal: Callable
    required: str


class Counterexample(Exception):
    pass


def check(spec):
    queue = deque([spec.start])
    paths = {spec.start: ()}
    incoming = defaultdict(set)
    seen = set()
    count = 0
    while queue:
        s = queue.popleft()
        for event, t in spec.edges(s):
            count += 1
            seen.add(event)
            path = paths[s] + (event,)
            if not spec.safe(s, event, t):
                raise Counterexample(f"{spec.name}: {' -> '.join(path)}: {s} => {t}")
            incoming[t].add(s)
            if t not in paths:
                paths[t] = path
                queue.append(t)

    # Least fixed point of goal union Pre(recoverable). Includes cycles
    # with an exit, rejects closed cycles outside the checkpoint set.
    recoverable = {s for s in paths if spec.goal(s)}
    queue.extend(recoverable)
    while queue:
        for s in incoming[queue.popleft()] - recoverable:
            recoverable.add(s)
            queue.append(s)
    for s, path in paths.items():
        if s not in recoverable:
            raise Counterexample(f"{spec.name}: no recovery after {path} at {s}")
    missing = set(spec.required.split()) - seen
    if missing:
        raise Counterexample(f"{spec.name}: uncovered events {sorted(missing)}")
    return len(paths), count


# Two durable writes. Terminal receipts can be redelivered in either order,
# including before start, during recovery and after a different run starts.
RESULTS = dict(done="done", failure="pending", park="parked", steer="pending")


def settlement(s):
    owner, state, receipt = s
    if state == "pending" and owner < 2:
        yield "start", (owner + 1, "running", "")
    if state == "parked":
        yield "reopen", (owner, "pending", receipt)
    for run, result in product((1, 2), RESULTS):
        event = f"{run}.{result}"
        if state == "running" and run == owner and not receipt:
            yield event, (run, state, result)
        else:
            yield event, s
    if state == "running" and receipt:
        yield "commit-error", s
        yield "settle", (owner, RESULTS[receipt], receipt)


def valid_settlement(s, event, t):
    owner, state, receipt = s
    if "." in event:
        run, result = event.split(".")
        if int(run) != owner or receipt or state != "running":
            return t == s
        return t == (owner, state, result)
    if event == "settle":
        return t == (owner, RESULTS[receipt], receipt) and state == "running"
    if event == "start":
        return state == "pending" and t == (owner + 1, "running", "")
    return t == ((owner, "pending", receipt) if event == "reopen" else s)


def settings(s):
    # Current two persisted fields, memory, uncommitted request.
    a, b, memory, dirty = s
    if dirty:
        yield "commit", (1-a, 1-b, 1-a, False)
        yield "io-error", (a, b, memory, False)
    else:
        yield "edit", (a, b, memory, True)
    yield "restart", (a, b, a, False)


def waiting(s):
    # Independent ordering of registration, receipt, finish, and wake.
    registered, received, ended, wakes = s
    if not registered and not ended:
        yield "register", (True, received, ended, wakes)
    yield "reply", (registered, True, ended, wakes)
    if registered:
        yield "end", (registered, received, True, wakes)
    if received and ended and not wakes:
        yield "collect", (registered, received, ended, wakes + 1)
    yield "duplicate", s


def transfer(s):
    # A valid archive may still lack originals. Four independent defects
    # and two independent declarations cover both directions of disagreement.
    phase, missing, declared, faults = s
    if phase == "list":
        for gap, claim, mask in product(range(2), range(2), range(16)):
            yield "upload", ("staged", gap, claim, mask)
    elif phase == "staged":
        yield "discard", ("list", 0, 0, 0)
        if faults or missing != declared:
            yield "reject", ("list", 0, 0, 0)
        else:
            yield "publish", ("imported", missing, declared, faults)
    elif phase == "imported":
        for action, page in [("save", "session"), ("denied", "inline")]:
            yield action, (page, missing, declared, faults)
    elif phase == "session":
        yield "redirect", ("detail", missing, declared, faults)
    else:
        yield "dismiss", ("list", 0, 0, 0)


def valid_transfer(s, event, t):
    if t[0] in ("imported", "session", "detail", "inline"):
        if t[1:] != s[1:] or t[1] != t[2] or any(t[3] & bit for bit in (1, 2, 4, 8)):
            return False
    if event == "denied":
        return t[0] == "inline"
    if t[0] == "detail":
        return s[0] == "session"
    if event == "reject":
        return bool(s[3] or s[1] != s[2]) and t[0] == "list"
    return True


def evidence(s):
    declared, retained, shown = s
    for bit in (1, 2):
        if not declared & bit:
            yield "declare", (declared | bit, retained, "")
        elif not retained & bit:
            yield "retain", (declared, retained | bit, "")
    if declared:
        coverage = "none" if not retained else "partial" if declared ^ retained else "full"
        yield coverage, (declared, retained, coverage)


def versions(s):
    # Revision 1 is frozen in a historical read. A correction, withdrawal
    # and subsequent read may occur in any order. 0 denotes no rendered view.
    head, frozen, withdrawn, view = s
    if head < 3:
        yield "correct", (head+1, frozen, withdrawn, 0)
    yield "withdraw", (head, frozen, True, 0)
    yield "current", (head, frozen, withdrawn, -1 if withdrawn else head)
    yield "history", (head, frozen, withdrawn, frozen)


def valid_version(s, event, t):
    if t[1] != 1 or t[0] < s[0]:
        return False
    if event == "current":
        return t[3] == (-1 if s[2] else s[0])
    if event == "history":
        return t[3] == s[1]
    return True


def ownership(s):
    # One item, two distinct holders. Late release for A cannot release B.
    owner, = s
    for actor in ("A", "B"):
        if not owner:
            yield "take-" + actor, (actor,)
        yield "release-" + actor, ("",) if actor == owner else s


def delivery(s):
    saved, delivered, read = s
    yield "persist", (True, delivered, read)
    if saved:
        yield "deliver", (saved, True, read)
        yield "read", (saved, delivered, True)
        yield "offline", (saved, False, read)


def snapshots(s):
    head, captured, published = s
    if head < 3:
        yield "change", (head+1, captured, published)
    if not captured:
        yield "capture", (head, head, 0)
    elif not published:
        yield "publish", (head, captured, captured)
        yield "abort", (head, 0, 0)


def request(s):
    # A one-call decision cannot be consumed by another request.
    approved, used, count = s
    for bit in (1, 2):
        if not approved & bit:
            yield f"approve-{bit}", (approved | bit, used, count)
        allowed = approved & bit and not used & bit
        yield f"consume-{bit}", (approved, used | bit, count+1) if allowed else s


def projection(s):
    # Cache after error remains a historical sample. Missing response is
    # never rendered as a measured zero.
    head, sample, fresh = s
    if head < 3:
        yield "advance", (head+1, sample, fresh)
    yield "fetch", (head, head, True)
    yield "fail", (head, sample, False)


def handoff(s):
    owner, replacing, stopped = s
    if owner == 1 and not stopped:
        yield "begin", (owner, True, False)
    if replacing:
        yield "recover", (owner if stopped else 2, False, stopped)
        yield "stop", (owner, True, True)
    yield "late", s


def action(s):
    state, joined = s
    if state == "open":
        yield "result", ("known", joined)
        yield "disconnect", ("unknown", joined)
    else:
        yield "collect", (state, True)


def export(s):
    # Server generation, browser download request and external local
    # persistence are distinct. The UI cannot observe the last outcome.
    made, asked, disk, verified = s
    if not made:
        yield "generate", (True, False, False, False)
        yield "error", s
    elif not asked:
        yield "download", (made, True, disk, verified)
    else:
        yield "save", (made, asked, True, verified)
        yield "cancel", s


def project(s):
    # One in-flight settings write. Deletion and publication serialize.
    exists, locked, generation = s
    if exists and not locked:
        yield "begin", (True, True, generation)
        yield "delete", (False, False, generation)
    if locked:
        yield "commit", (True, False, 1-generation)
        yield "abort", (True, False, generation)
        yield "busy", s
    if not exists:
        yield "stale-write", s


def pause(s):
    manual, repair = s
    yield "pause", (True, repair)
    yield "restart", (manual, True)
    if repair:
        yield "reconcile", (manual, False)
        yield "error", s
    else:
        yield "resume", (False, repair)


def creation(s):
    exists, created, tick = s
    yield "upsert", (True, not exists, tick)
    yield "clock", (exists, created, 1-tick)
    yield "rollback", s


def revision(s):
    head, draft, removed = s
    if not removed:
        yield "read", (head, head, False)
        if head < 3:
            yield "edit", (head+1, draft, False)
        if draft:
            if draft == head:
                yield "remove", (head, draft, True)
            else:
                yield "conflict", s


def report(s):
    # Snapshot claim version vs cited version. A withdrawn reference and a
    # copy with the wrong digest are independently invalid.
    if not s:
        for record in product((1, 2), (1, 2), (False, True), (False, True)):
            yield "draft", record + ("draft",)
    elif s[-1] == "draft":
        head, claim, withdrawn, intact, _ = s
        verdict = "accept" if head == claim and intact and not withdrawn else "reject"
        yield verdict, s[:-1] + (verdict,)
    else:
        yield "reset", ()


def goal_receipt(s):
    head, stamp, warning = s
    if not stamp:
        yield "sign", (head, head, False)
    else:
        yield "reopen", (head, 0, False)
    if head < 3:
        yield "correct", (head+1, stamp, bool(stamp))


def metric(s):
    attempts, successes, value = s
    if attempts < 2:
        yield "hit", (attempts+1, successes+1, "pending")
        yield "miss", (attempts+1, successes, "pending")
    yield "compute", (attempts, successes, successes/attempts if attempts else None)


def stream(s):
    phase, delivered = s
    if phase == "open":
        yield "write", ("writing", delivered)
    if phase == "writing":
        yield "complete", ("open", True)
        yield "timeout", ("closed", delivered)
    if phase != "closed":
        yield "close", ("closed", delivered)
    else:
        yield "late", s


def connection(s):
    if not s:
        for success, nonempty, identified in product((False, True), repeat=3):
            yield "response", (success, nonempty, identified)
    elif len(s) == 3:
        ok = s[0] and s[1]
        yield "check", (*s, ok, ok and s[2])
    else:
        yield "reset", ()


def artifact(s):
    identity, body, cited = s
    if not identity:
        yield "identify", (True, body, cited)
    if not body:
        yield "bytes", (identity, b" raw ", cited)
    yield "cite", (identity, body, body if identity and body else None)


# Documents: both goals can be at v1. A draft can outlive its goal and
# the history endpoint observes the ledger independently of the card.
def editor(s):
    live, card, draft, shown = s
    if live:
        yield "close", (None, card, draft, shown)
        if live[1] == 1:
            yield "advance", ((live[0], 2), card, draft, shown)
    else:
        yield "replace", (("B", 1), card, draft, shown)
    yield "refresh", (live, live, draft, None)
    if draft:
        yield "cancel", (live, card, None, None)
        if card and draft[0] == card[0] and draft != card:
            yield "rebase", (live, card, card, None)
        if draft == live == card:
            yield "unchanged", (live, card, None, None)
            if live[1] == 1:
                yield "save", ((live[0], 2), card, None, None)
        else:
            yield "conflict", s
    elif card:
        yield "edit", (live, card, card, None)
        yield "history", (live, card, None, live if live == card else None)


def valid_editor(s, event, t):
    live, card, draft, shown = t
    return ((shown is None or shown == card) and
            (event != "history" or (shown is not None) == (live == card)) and
            (not s[2] or draft == s[2] or event in ("cancel", "save", "unchanged", "rebase")) and
            (event != "rebase" or (draft == s[1] and draft[0] == s[2][0])) and
            (event != "refresh" or card == s[0]) and
            (event != "edit" or draft == s[1]) and
            (event not in ("save", "unchanged") or s[0] == s[1] == s[2]) and
            (event != "save" or live == (s[0][0], s[0][1] + 1)) and
            (event != "conflict" or t == s))


def submission(s):
    if not s:
        for text, rev, extra in product((None, "", "x"), (None, 0, 1), (False, True)):
            yield "submit", (text, rev, extra)
    elif len(s) == 3:
        text, rev, extra = s
        if extra or text is None or not text.strip() or rev is None:
            yield "invalid", (*s, 0)
        elif rev:
            yield "stale", (*s, 0)
        else:
            yield "commit", (*s, 1)


def newest_open(pair):
    return next((j for j in range(len(pair) - 1, -1, -1) if pair[j] == "open"), None)


def goals(s):
    a, b, _ = s
    allowed = {"open": ("met", "closed"), "met": ("closed", "open"), "closed": ()}
    for i, status in enumerate((a, b)):
        for event, value in (("met", "met"), ("close", "closed"), ("reopen", "open")):
            if value not in allowed[status]:
                continue
            pair = [a, b]
            pair[i] = value
            yield event, (*pair, newest_open(pair))


def valid_goals(s, event, t):
    if t[2] != newest_open(t[:2]):
        return False
    allowed = {("open", "met"), ("open", "closed"), ("met", "open"), ("met", "closed")}
    changed = [(s[i], t[i]) for i in range(2) if s[i] != t[i]]
    return len(changed) == 1 and changed[0] in allowed


# One intent, one project slot, two automatic attempts. Timers carry the run
# generation that scheduled them, so an older timer cannot act on a newer run.
def scheduler(s):
    phase, gen, timer, busy = s
    if phase == "pending" and gen < 3 and not busy:
        yield "start", ("running", gen + 1, 0, False)
    if phase == "running" and gen in (1, 2):
        yield "fail", ("pending", gen, gen, False)
    if phase == "running":
        yield "finish", ("done", gen, 0, False)
    if phase in ("pending", "running"):
        yield "park", ("parked", gen, 0, busy)
    if phase == "parked":
        yield "reopen", ("pending", gen, 0, busy)
    if phase != "running" and not busy:
        yield "claim-slot", (phase, gen, timer, True)
    if busy:
        yield "release-slot", (phase, gen, timer, False)
    for token in (1, 2, 3):
        event = f"timer-{token}"
        if phase == "pending" and timer == token:
            if busy:
                yield event, ("pending", gen, 0, True)
            elif gen < 3:
                yield event, ("running", gen + 1, 0, False)
            else:
                yield event, s
        else:
            yield event, s


def valid_scheduler(s, event, t):
    phase, gen, timer, busy = s
    if timer and (phase != "pending" or timer != gen):
        return False
    if phase == "running" and (busy or gen < 1):
        return False
    if t[1] < gen or t[1] > 3:
        return False
    if t[2] and (t[0] != "pending" or t[2] != t[1]):
        return False
    if t[0] == "running" and (t[3] or t[1] < 1):
        return False
    if event == "start":
        return phase == "pending" and gen < 3 and not busy and t == ("running", gen + 1, 0, False)
    if event == "fail":
        return phase == "running" and gen in (1, 2) and t == ("pending", gen, gen, False)
    if event == "finish":
        return phase == "running" and t == ("done", gen, 0, False)
    if event == "park":
        return phase in ("pending", "running") and t == ("parked", gen, 0, busy)
    if event == "reopen":
        return phase == "parked" and t == ("pending", gen, 0, busy)
    if event == "claim-slot":
        return phase != "running" and not busy and t == (phase, gen, timer, True)
    if event == "release-slot":
        return busy and t == (phase, gen, timer, False)
    if event.startswith("timer-"):
        token = int(event.split("-")[1])
        if phase == "pending" and timer == token:
            if busy:
                return t == ("pending", gen, 0, True)
            if gen < 3:
                return t == ("running", gen + 1, 0, False)
            return t == s
        return t == s
    return False


# One unread message. Local prompt/error/old-session events never advance the
# cursor; only a host acknowledgement can, and a crash before commit re-injects.
def inbox(s):
    pending, shown, ack, cursor, prompt = s
    if pending and not cursor:
        yield "read-ok", (1, 1, 0, 0, 0)
        yield "read-fail", (1, 0, 0, 0, 0)
        if shown:
            yield "non-ack", s
            yield "stale-ack", s
            yield "run-end", (1, 0, 0, 0, 0)
            if not ack:
                yield "prompt", (1, 1, ack, 0, 1)
                yield "host-ack", (1, 1, 1, 0, prompt)
            else:
                yield "commit", (0, 0, 0, 1, 0)
                yield "commit-error", (1, 0, 0, 0, 0)
    else:
        yield "non-ack", s
        yield "stale-ack", s


def valid_inbox(s, event, t):
    pending, shown, ack, cursor, prompt = s
    if (t[3] == 1) != (t[0] == 0):
        return False
    if event in ("non-ack", "stale-ack"):
        return t == s
    if event == "read-ok":
        return bool(pending and not cursor) and t == (1, 1, 0, 0, 0)
    if event == "read-fail":
        return bool(pending and not cursor) and t == (1, 0, 0, 0, 0)
    if event == "prompt":
        return bool(pending and shown and not ack) and t == (1, 1, ack, 0, 1)
    if event == "host-ack":
        return bool(pending and shown and not ack) and t == (1, 1, 1, 0, prompt)
    if event == "commit":
        return bool(pending and shown and ack) and t == (0, 0, 0, 1, 0)
    if event == "commit-error":
        return bool(pending and shown and ack) and t == (1, 0, 0, 0, 0)
    if event == "run-end":
        return bool(pending and shown) and t == (1, 0, 0, 0, 0)
    return False


def advertised_session(binding, marker, fresh):
    if binding == "bound" and marker == "new":
        return "new"
    if binding == "none" and fresh and marker != "none":
        return marker
    return None


# A new run owns an empty binding before its first session event. The marker
# may still name the previous run's session; it must not be advertised until
# both the binding and marker name the current session. Freshness fallback is
# valid only for legacy runs that have no binding at all.
def session_owner(s):
    binding, marker, fresh, advertised = s
    yield "advertise", (binding, marker, fresh, advertised_session(binding, marker, fresh))
    if binding != "empty":
        yield "start-new-run", ("empty", marker, fresh, None)
    if binding == "empty":
        yield "bind-current", ("bound", "new", True, None)
    if binding == "none":
        yield "age-marker", (binding, marker, False, None)


def valid_session_owner(s, event, t):
    binding, marker, fresh, advertised = s
    if t[3] is not None and t[3] != advertised_session(t[0], t[1], t[2]):
        return False
    if event == "advertise":
        return t == (binding, marker, fresh, advertised_session(binding, marker, fresh))
    if event == "start-new-run":
        return t == ("empty", marker, fresh, None)
    if event == "bind-current":
        return binding == "empty" and t == ("bound", "new", True, None)
    if event == "age-marker":
        return binding == "none" and t[:1] == s[:1] and t[1:3] == (marker, False)
    return False


def idempotency(s):
    phase, sends, journal = s
    if phase == "empty":
        yield "submit-a0", ("sent", 1, 1)
    elif phase in ("sent", "done"):
        yield "replay-a0", s
        yield "conflict-a1", s
        yield "conflict-b", s
        if phase == "sent":
            yield "target-done", ("done", sends, journal)


def valid_idempotency(s, event, t):
    phase, sends, journal = s
    if t[2] != t[1]:
        return False
    if event == "submit-a0":
        return phase == "empty" and t == ("sent", 1, 1)
    if event in ("replay-a0", "conflict-a1", "conflict-b"):
        return phase in ("sent", "done") and t == s and sends == 1
    if event == "target-done":
        return phase == "sent" and t == ("done", sends, journal) and sends == 1
    return False


# Full/layered snapshots: both modes share one schema; edits make a snapshot
# stale until refreshed; prompt assembly carries current docs once.
def contract(s):
    mode, desc, snapshot, schema, served, copies = s
    yield "switch", (1 - mode, desc, snapshot, schema, None, 1)
    if desc < 2:
        yield "edit", (mode, desc + 1, snapshot, schema, None, 1)
    yield "snapshot", (mode, desc, desc, schema, None, 1)
    yield "handoff", (mode, desc, snapshot, schema, None, 1)
    if desc == snapshot and copies == 1:
        yield "serve", (mode, desc, snapshot, schema, (mode, desc, snapshot, schema, 1), 1)
    else:
        yield "serve", s


def valid_contract(s, event, t):
    mode, desc, snapshot, schema, served, copies = s
    if t[5] != 1 or t[3] != schema:
        return False
    if served is not None and served != (mode, desc, snapshot, schema, 1):
        return False
    if event == "switch":
        return t == (1 - mode, desc, snapshot, schema, None, 1)
    if event == "edit":
        return desc < 2 and t == (mode, desc + 1, snapshot, schema, None, 1)
    if event == "snapshot":
        return t == (mode, desc, desc, schema, None, 1)
    if event == "handoff":
        return t == (mode, desc, snapshot, schema, None, 1)
    if event == "serve":
        if desc == snapshot and copies == 1:
            return t == (mode, desc, snapshot, schema, (mode, desc, snapshot, schema, 1), 1)
        return t == s
    return False


# A read view distinguishes loading, an empty successful result and failure.
# Failure never renders an empty collection; retry returns to loading.
def read_state(s):
    phase, rows = s
    if phase == "loading":
        yield "data", ("loaded", 1)
        yield "empty", ("loaded", 0)
        yield "fail", ("failed", None)
    elif phase == "loaded":
        yield "refresh", ("loading", None)
    else:
        yield "retry", ("loading", None)


def valid_read_state(s, event, t):
    phase, rows = s
    if event == "data":
        return phase == "loading" and t == ("loaded", 1)
    if event == "empty":
        return phase == "loading" and t == ("loaded", 0)
    if event == "fail":
        return phase == "loading" and t == ("failed", None)
    if event == "refresh":
        return phase == "loaded" and t == ("loading", None)
    if event == "retry":
        return phase == "failed" and t == ("loading", None)
    return False


# One fact detail view. A new server version clears the old payload before the
# replacement is fetched; a failed fetch keeps the error and no old detail.
def detail_view(s):
    server, shown, failed, loading = s
    if not loading:
        yield "fetch", (server, shown, False, True)
        if server == 1:
            yield "advance", (2, 0, False, False)
    else:
        yield "resolve", (server, server, False, False)
        yield "fail", (server, 0, True, False)


def valid_detail_view(s, event, t):
    server, shown, failed, loading = s
    if t[1] not in (0, t[0]) or (t[2] and t[3]):
        return False
    if t[2] and t[1] != 0:
        return False
    if event == "fetch":
        return not loading and t == (server, shown, False, True)
    if event == "advance":
        return not loading and server == 1 and t == (2, 0, False, False)
    if event == "resolve":
        return loading and t == (server, server, False, False)
    if event == "fail":
        return loading and t == (server, 0, True, False)
    return False


def continue_done(s):
    phase, declared, busy = s
    if phase == "done":
        if busy:
            yield "release", (phase, declared, False)
            yield "continue", s
        else:
            yield "continue", ("running", False, False)
    if phase == "running":
        yield "finish", ("done", True, False)


def valid_continue_done(s, event, t):
    phase, declared, busy = s
    if not declared and phase == "done":
        return False
    if event == "release":
        return busy and t == (phase, declared, False)
    if event == "continue":
        if phase != "done":
            return False
        if busy:
            return t == s and declared
        return t == ("running", False, False)
    if event == "finish":
        return phase == "running" and t == ("done", True, False)
    return False


# A run ending (yield, watchdog, timeout) frees the project slot. If dispatchable
# pending work exists, the scheduler must queue a wake; consuming it enables
# dispatch. A free slot with pending work and no queued/consumed wake is a stall.
def wake(s):
    slot, pending, queued = s
    if slot == "busy":
        yield "yield", ("free", pending, "queued" if pending else "none")
    if queued == "queued":
        yield "consume", (slot, pending, "consumed")
    if slot == "free" and pending and queued == "consumed":
        yield "dispatch", ("busy", False, "none")


def valid_wake(s, event, t):
    slot, pending, queued = s
    if t[0] == "free" and t[1] and t[2] == "none":
        return False
    if event == "yield":
        return slot == "busy" and t == ("free", pending, "queued" if pending else "none")
    if event == "consume":
        return queued == "queued" and t == (slot, pending, "consumed")
    if event == "dispatch":
        return slot == "free" and pending and queued == "consumed" and t == ("busy", False, "none")
    return False


# UTC minutes 0 and 1, two nodes. An observation can be read in either
# time zone. Keep the raw events for an independent conservation check.
def buckets(s):
    events, rows = s
    if len(events) < 2:
        for node, minute, offset in product("ab", (0, 1), (0, 480)):
            local = minute + offset
            totals = dict(rows)
            key = node, local - offset
            totals[key] = totals.get(key, 0) + 1
            yield "local" if offset else "utc", (events + ((node, minute),), tuple(sorted(totals.items())))


def valid_buckets(s, event, t):
    events, rows = t
    return (events[:-1] == s[0] and len(rows) == len(set(events)) and
            all(dict(rows).get(k) == events.count(k) for k in events))


def labels(s):
    yield "unknown", s
    yield "write-error", s
    yield "redeclare", s
    yield "single", (1-s[0], s[1])
    for value in (0, 1):
        yield "batch", (value, value)


def traffic(s):
    selected, reply, partial = s
    yield "switch", (3-selected, None, None)
    for ref, preview, truncated in product((1, 2), (0, 1), (0, 1)):
        if ref == selected:
            yield "read", (selected, (ref, preview, truncated), bool(preview or truncated))
        else:
            yield "late", s


def reviews(s):
    version, records = s
    if version == 1:
        yield "correct", (2, records)
    if len(records) < 2:
        for event in ("attempt", "pass", "reject"):
            yield event, (version, records + ((version, event),))


def evaluation(s):
    if len(s[0]) < 3:
        for event in ("unjudged", "failed", "passed"):
            yield event, (s[0] + (event,), s[1] + (event == "failed"), s[2] + (event == "unjudged"))


def host_view(s):
    yield "missing", (None, None, "unknown")
    for online, ready in product((False, True), repeat=2):
        yield "sample", (online, ready, "offline" if not online else "ready" if ready else "limited")


def node_view(s):
    for checked, online, busy in product((False, True), repeat=3):
        yield "poll", (checked, online, busy, online if checked else None)


def pause_view(s):
    for contract, legacy in product((None, False, True), (False, True)):
        yield "read", (contract, legacy, legacy if contract is None else contract)


def specs():
    yield Spec("editor", (("A", 1), ("A", 1), None, None), editor, valid_editor,
               lambda s: not s[2] and s[0] == s[1], "edit close replace refresh history save unchanged conflict advance cancel rebase")
    yield Spec("document-put", (), submission,
               lambda s, e, t: not s or (t[:3] == s and t[3] == int(bool(
                   s[0] is not None and s[0].strip() and s[1] == 0 and not s[2]))
                   and (e == "invalid") == (None in s[:2] or not s[0].strip() or s[2])),
               lambda s: len(s) == 4, "submit invalid stale commit")
    yield Spec("current-goal", ("open", "open", 1), goals, valid_goals,
               lambda s: s[2] is None, "met close reopen")
    yield Spec("scheduler", ("pending", 0, 0, False), scheduler, valid_scheduler,
               lambda s: s[0] in ("done", "parked"),
               "start fail finish park reopen claim-slot release-slot timer-1 timer-2 timer-3")
    yield Spec("inbox-ack", (1, 0, 0, 0, 0), inbox, valid_inbox,
               lambda s: s[3] == 1,
               "read-ok read-fail prompt non-ack stale-ack host-ack commit commit-error run-end")
    yield Spec("session-owner", ("none", "old", True, None), session_owner, valid_session_owner,
               lambda s: s[3] is not None,
               "advertise start-new-run bind-current age-marker")
    yield Spec("idempotency", ("empty", 0, 0), idempotency, valid_idempotency,
               lambda s: s[0] in ("sent", "done"),
               "submit-a0 replay-a0 conflict-a1 conflict-b target-done")
    yield Spec("contract", (0, 1, 1, 1, None, 1), contract, valid_contract,
               lambda s: s[4] is not None,
               "switch edit snapshot serve handoff")
    yield Spec("read-state", ("loading", None), read_state, valid_read_state,
               lambda s: s[0] == "loaded", "data empty fail retry refresh")
    yield Spec("detail-view", (1, 1, False, False), detail_view, valid_detail_view,
               lambda s: s[1] == s[0] and not s[2], "fetch advance resolve fail")
    yield Spec("continue", ("done", True, True), continue_done, valid_continue_done,
               lambda s: s[0] == "done", "release continue finish")
    yield Spec("wake", ("busy", True, "none"), wake, valid_wake,
               lambda s: not s[1], "yield consume dispatch")
    yield Spec("fleet", ((), ()), buckets, valid_buckets,
               lambda s: len(s[0]) == 2, "local utc")
    yield Spec("library-labels", (0, 0), labels,
               lambda s, e, t: (t[0] == t[1] if e == "batch" else t[1] == s[1] if e == "single" else s == t),
               lambda s: s[0] == s[1], "unknown write-error redeclare batch single")
    yield Spec("traffic-view", (1, None, None), traffic,
               lambda s, e, t: (e != "late" or t == s) and
               (e != "read" or (t[1] is not None and t[0] == s[0])) and
               (e != "switch" or (t[0] != s[0] and t[1:] == (None, None))) and
               (t[1] is None or (t[0] == t[1][0] and t[2] == any(t[1][1:]))),
               lambda s: s[1] is not None, "switch read late")
    yield Spec("review-record", (1, ()), reviews,
               lambda s, e, t: t == ((2, s[1]) if e == "correct" else (s[0], s[1] + ((s[0], e),))),
               lambda s: bool(s[1]), "correct pass reject attempt")
    yield Spec("eval-record", ((), 0, 0), evaluation,
               lambda s, e, t: t[0] == s[0] + (e,) and t[1:] == (t[0].count("failed"), t[0].count("unjudged")),
               lambda s: len(s[0]) == 3, "unjudged failed passed")
    yield Spec("host-view", (None, None, "unknown"), host_view,
               lambda s, e, t: t[2] == {(None, None): "unknown", (False, False): "offline",
                   (False, True): "offline", (True, False): "limited", (True, True): "ready"}[t[:2]],
               lambda s: s[2] == "ready", "sample missing")
    yield Spec("node-view", (False, False, False, None), node_view,
               lambda s, e, t: (t[3] is None) == (not t[0]) and (not t[0] or t[3] == t[1]),
               lambda s: s[0], "poll")
    yield Spec("pause-view", (None, False, False), pause_view,
               lambda s, e, t: t[2] == t[int(t[0] is None)],
               lambda s: s[0] is not None, "read")
    yield Spec("metric", (0, 0, "pending"), metric,
               lambda s, e, t: e != "compute" or (t[2] is None if not t[0] else
                   t[2] is not None and t[2]*t[0] == t[1]),
               lambda s: s[2] != "pending", "compute hit miss")
    yield Spec("stream", ("open", False), stream,
               lambda s, e, t: t[1] == (s[1] or e == "complete") and
               (s[0] != "closed" or s == t),
               lambda s: s[0] == "closed", "write timeout close late complete")
    yield Spec("connection", (), connection,
               lambda s, e, t: e != "check" or (t[3] == all(s[:2]) and t[4] == all(s)),
               lambda s: len(s) == 5, "response check reset")
    yield Spec("artifact", (False, None, None), artifact,
               lambda s, e, t: e != "cite" or (t[2] == s[1] if s[0] else t[2] is None),
               lambda s: s[2] is not None, "identify bytes cite")
    yield Spec("report", (), report,
               lambda s, e, t: e not in ("accept", "reject") or
               ((t[-1] == "reject") == (s[0] != s[1] or s[2] or not s[3]) and t[:-1] == s[:-1]),
               lambda s: bool(s) and s[-1] != "draft", "draft reject accept reset")
    yield Spec("goal", (1, 0, False), goal_receipt,
               lambda s, e, t: (e != "correct" or t[1] == s[1]) and
               t[2] == (t[1] != 0 and t[1] != t[0]),
               lambda s: not s[2], "reopen correct sign")
    yield Spec("project", (True, False, 0), project,
               lambda s, e, t: (s[0] or t == s) and (not s[1] or t[0]) and
               (s[2] != t[2]) == (e == "commit"),
               lambda s: not s[1], "commit delete abort busy stale-write")
    yield Spec("pause", (False, False), pause,
               lambda s, e, t: (not s[0] or e == "resume" or t[0]) and
               (not s[1] or e == "reconcile" or t[1]),
               lambda s: not s[1], "pause resume error restart reconcile")
    yield Spec("creation", (False, False, 0), creation,
               lambda s, e, t: t[:2] == ((True, not s[0]) if e == "upsert" else s[:2]),
               lambda s: s[0], "upsert clock rollback")
    yield Spec("document", (1, 0, False), revision,
               lambda s, e, t: (not t[2] or s[0] == s[1] != 0) and
               (e != "conflict" or s == t),
               lambda s: s[2] or s[0] == s[1], "read edit conflict remove")
    yield Spec("settlement", (0, "pending", ""), settlement, valid_settlement,
               lambda s: s[1] == "done" or (s[0] == 2 and s[1] == "pending"),
               "1.park 2.done start reopen commit-error settle")
    yield Spec("settings", (0, 0, 0, False), settings,
               lambda s, e, t: t[0] == t[1] == t[2] and (t[0] != s[0]) == (e == "commit"),
               lambda s: not s[3], "commit io-error restart")
    yield Spec("wait", (False, False, False, 0), waiting,
               lambda s, e, t: t[3] == 0 or (t[3] == 1 and all(t[:3])),
               lambda s: s[3] == 1, "register reply end collect duplicate")
    yield Spec("archive-ui", ("list", 0, 0, 0), transfer, valid_transfer,
               lambda s: s[0] in ("list", "inline", "detail"),
               "reject publish save denied redirect discard")
    yield Spec("coverage", (0, 0, ""), evidence,
               lambda s, e, t: not (t[1] & ~t[0]) and (not t[2] or
                   (t[2] == "full") == (t[0] == t[1]) and (t[2] == "none") == (t[1] == 0)),
               lambda s: bool(s[2]), "none partial full")
    yield Spec("fact-history", (1, 1, False, 0), versions, valid_version,
               lambda s: bool(s[3]), "correct withdraw current history")
    yield Spec("resource", ("",), ownership,
               lambda s, e, t: (not s[0] or s == t or e == "release-" + s[0]),
               lambda s: not s[0], "take-A take-B release-A release-B")
    yield Spec("messages", (False, False, False), delivery,
               lambda s, e, t: t[2] == (s[2] or e == "read") and (t[0] or not any(t[1:])),
               lambda s: s[2], "offline deliver read")
    # Same snapshot isolation law at separate boundaries. No assumption of
    # a common transaction or a run-wide document version.
    for name in ("ledger-backup", "handoff-input"):
        yield Spec(name, (1, 0, 0), snapshots,
                   lambda s, e, t: (not t[2] or t[2] == t[1]) and
                   (e != "change" or t[1:] == s[1:]) and (e != "capture" or t[1] == s[0]),
                   lambda s: bool(s[2]), "capture abort change publish")
    yield Spec("approval", (0, 0, 0), request,
               lambda s, e, t: t[2] == t[1].bit_count() and not (t[1] & ~t[0]) and
               (t[1] == s[1] or e == f"consume-{t[1] ^ s[1]}" and s[0] == t[0]),
               lambda s: s[1] == 3, "consume-1 consume-2")
    yield Spec("board", (1, None, False), projection,
               lambda s, e, t: (e != "fail" or (t[1] == s[1] and not t[2])) and
               (e != "fetch" or t[1] == s[0]),
               lambda s: s[2], "fetch advance fail")
    yield Spec("handoff", (1, False, False), handoff,
               lambda s, e, t: t[0] >= s[0] and (not s[2] or t[0] == s[0]) and
               (e != "late" or s == t),
               lambda s: not s[1], "begin stop recover late")
    yield Spec("action-receipt", ("open", False), action,
               lambda s, e, t: (e != "disconnect" or t[0] == "unknown") and
               (not t[1] or t[0] == s[0] != "open"),
               lambda s: s[1], "disconnect result collect")
    yield Spec("export", (False,)*4, export,
               lambda s, e, t: not t[3] and (not t[1] or t[0]) and (not t[2] or t[1]),
               lambda s: s[1], "generate error download cancel save")


if __name__ == "__main__":
    totals = [0, 0, 0]
    for model in specs():
        nodes, edges = check(model)
        print(f"{model.name:20} {nodes:4} states {edges:5} edges")
        totals = [totals[0]+1, totals[1]+nodes, totals[2]+edges]
    print("%d models, %d states, %d edges" % tuple(totals))
