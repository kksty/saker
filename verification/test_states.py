"""Negative controls: inject a single broken transition into each machine."""
import unittest
from dataclasses import replace

from check_states import Counterexample, check, specs


class StateChecks(unittest.TestCase):
    def test_obligations(self):
        for spec in specs():
            with self.subTest(spec=spec.name):
                check(spec)

    def test_corrupt_transitions(self):
        faults = {
            "editor": ("history", lambda s, t: (*t[:3], s[0])),
            "document-put": ("invalid", lambda s, t: (*s, 1)),
            "current-goal": ("met", lambda s, t: (*t[:2], 0)),
            "fleet": ("local", lambda s, t: (t[0], ())),
            "library-labels": ("write-error", lambda s, t: (1, 0)),
            "traffic-view": ("late", lambda s, t: (s[0], (3-s[0], 0, 0), False)),
            "review-record": ("reject", lambda s, t: (2, t[1])),
            "eval-record": ("unjudged", lambda s, t: (t[0], t[1]+1, t[2])),
            "host-view": ("missing", lambda s, t: (None, None, "ready")),
            "node-view": ("poll", lambda s, t: (*t[:3], t[2])),
            "pause-view": ("read", lambda s, t: (*t[:2], "resume")),
            "completion-idle": ("read", lambda s, t: (False, *t[1:])),
            "settlement": ("1.done", lambda s, t: (1, "done", "done") if s[1] == "parked" else t),
            "wait": ("duplicate", lambda s, t: (*t[:3], 2)),
            "archive-ui": ("reject", lambda s, t: ("imported", *s[1:])),
            "settings": ("io-error", lambda s, t: (1-t[0], *t[1:])),
            "resource": ("release-A", lambda s, t: ("",)),
            "coverage": ("partial", lambda s, t: (*t[:2], "full")),
            "fact-history": ("history", lambda s, t: (*t[:3], t[0])),
            "messages": ("deliver", lambda s, t: (True, True, True)),
            "approval": ("consume-1", lambda s, t: (s[0], t[1], s[2]+1) if s[1] & 1 else t),
            "metric": ("compute", lambda s, t: (s[0], s[1], 0)),
            "stream": ("timeout", lambda s, t: ("closed", True)),
            "artifact": ("cite", lambda s, t: (s[0], s[1], s[1])),
            "connection": ("check", lambda s, t: (*s, True, True)),
            "board": ("fail", lambda s, t: (s[0], 0, True)),
            "action-receipt": ("disconnect", lambda s, t: ("known", False)),
            "handoff": ("recover", lambda s, t: (2, False, s[2])),
            "export": ("download", lambda s, t: (*t[:3], True)),
            "project": ("stale-write", lambda s, t: (True, False, 0)),
            "pause": ("reconcile", lambda s, t: (False, False)),
            "creation": ("upsert", lambda s, t: (True, True, s[2])),
            "document": ("conflict", lambda s, t: (*t[:2], True)),
            "report": ("reject", lambda s, t: (*t[:-1], "accept")),
            "goal": ("correct", lambda s, t: (t[0], t[0], False)),
            "scheduler": ("timer-1", lambda s, t: ("running", min(s[1]+1, 3), 0, False)),
            "inbox-ack": ("prompt", lambda s, t: (0, 0, 0, 1, 1)),
            "session-owner": ("advertise", lambda s, t: (*t[:2], "old" if s[1] == "old" else t[2])),
            "idempotency": ("replay-a0", lambda s, t: ("sent", s[1] + 1, s[2] + 1)),
            "contract": ("serve", lambda s, t: (s[0], s[1], s[2], s[3],
                                                 (s[0], s[2], s[2], s[3], 1), 1)),
            "read-state": ("fail", lambda s, t: ("loaded", 0)),
            "detail-view": ("advance", lambda s, t: (t[0], s[1], t[2], t[3])),
            "continue": ("continue", lambda s, t: ("done", False, True) if s[2] else t),
            "wake": ("yield", lambda s, t: ("free", s[1], "none")),
        }
        for name in ("ledger-backup", "handoff-input"):
            faults[name] = ("publish", lambda s, t: (*t[:2], t[0]))
        for spec in specs():
            trigger, corrupt = faults[spec.name]

            def mutant(s):
                for event, t in spec.edges(s):
                    yield event, corrupt(s, t) if event == trigger else t

            with self.subTest(spec=spec.name):
                with self.assertRaisesRegex(Counterexample, " => "):
                    check(replace(spec, edges=mutant))

    def test_editor_loss_on_refresh(self):
        spec = next(m for m in specs() if m.name == "editor")

        def lose_draft(s):
            for event, t in spec.edges(s):
                if event == "refresh" and not s[0]:
                    t = (None, None, None, None)
                yield event, t

        with self.assertRaisesRegex(Counterexample, "close -> edit -> refresh"):
            check(replace(spec, edges=lose_draft))

    def test_closed_cycle(self):
        spec = next(m for m in specs() if m.name == "settings")

        def stuck(s):
            for e, t in spec.edges(s):
                if not s[3] or e == "io-error":
                    yield e, s if s[3] else t

        with self.assertRaisesRegex(Counterexample, "no recovery after .*edit"):
            check(replace(spec, edges=stuck))

    def test_missing_event(self):
        spec = next(m for m in specs() if m.name == "archive-ui")
        with self.assertRaisesRegex(Counterexample, "uncovered events .*denied"):
            check(replace(spec, edges=lambda s: ((e, t) for e, t in spec.edges(s) if e != "denied")))

    def test_shortest_trace(self):
        spec = next(m for m in specs() if m.name == "archive-ui")

        def lost(s):
            for e, t in spec.edges(s):
                yield e, ("detail", *s[1:]) if e == "denied" else t

        with self.assertRaisesRegex(Counterexample, "upload -> publish -> denied:"):
            check(replace(spec, edges=lost))

    def test_current_goal_is_the_newest_open_goal(self):
        spec = next(m for m in specs() if m.name == "current-goal")

        def oldest(s):
            for event, t in spec.edges(s):
                if event == "reopen":
                    t = (*t[:2], 0)
                yield event, t

        with self.assertRaises(Counterexample):
            check(replace(spec, edges=oldest))

    def test_document_put_rejects_blank_text(self):
        spec = next(m for m in specs() if m.name == "document-put")

        def accept_blank(s):
            for event, t in spec.edges(s):
                if event == "invalid" and s[0] == "" and s[1] == 0 and not s[2]:
                    t = (*s, 1)
                yield event, t

        with self.assertRaises(Counterexample):
            check(replace(spec, edges=accept_blank))

    def test_scheduler_old_timer_and_capacity(self):
        spec = next(m for m in specs() if m.name == "scheduler")

        def stale(s):
            for event, t in spec.edges(s):
                if event == "timer-1" and s[0] == "running":
                    t = ("running", s[1] + 1, 0, False)
                yield event, t

        with self.assertRaisesRegex(Counterexample, "start -> timer-1:"):
            check(replace(spec, edges=stale))

        def overbook(s):
            for event, t in spec.edges(s):
                yield event, t
            if s[0] == "pending" and s[3]:
                yield "start", ("running", s[1] + 1, 0, False)

        with self.assertRaises(Counterexample):
            check(replace(spec, edges=overbook))

    def test_inbox_local_events_never_advance_the_cursor(self):
        spec = next(m for m in specs() if m.name == "inbox-ack")

        def local_commit(s):
            for event, t in spec.edges(s):
                if event in ("prompt", "non-ack", "stale-ack"):
                    t = (0, 0, 0, 1, t[4])
                yield event, t

        with self.assertRaisesRegex(Counterexample, "read-ok -> (prompt|non-ack|stale-ack):"):
            check(replace(spec, edges=local_commit))

    def test_unread_unknown_cannot_be_reported_as_idle_after_completion(self):
        spec = next(m for m in specs() if m.name == "completion-idle")

        def assume_empty(s):
            for event, t in spec.edges(s):
                if event == "not-idle" and s[1:] == (True, "unknown"):
                    event = "idle"
                yield event, t

        with self.assertRaisesRegex(Counterexample, "complete -> idle:"):
            check(replace(spec, edges=assume_empty))

    def test_session_owner_never_advertises_stale_marker(self):
        spec = next(m for m in specs() if m.name == "session-owner")

        def stale(s):
            for event, t in spec.edges(s):
                if event == "advertise" and s[0] == "empty":
                    t = (*t[:2], s[1])
                yield event, t

        with self.assertRaisesRegex(Counterexample, "start-new-run -> advertise:"):
            check(replace(spec, edges=stale))

    def test_idempotency_replay_never_resends_or_rewrites_journal(self):
        spec = next(m for m in specs() if m.name == "idempotency")

        def resend(s):
            for event, t in spec.edges(s):
                if event == "replay-a0":
                    t = ("sent", s[1] + 1, s[2] + 1)
                yield event, t

        with self.assertRaisesRegex(Counterexample, "submit-a0 -> replay-a0:"):
            check(replace(spec, edges=resend))

    def test_contract_switch_keeps_schema_and_unique_docs(self):
        spec = next(m for m in specs() if m.name == "contract")

        def mutate_schema(s):
            for event, t in spec.edges(s):
                if event == "switch":
                    t = (t[0], t[1], t[2], t[3] + 1, t[4], t[5])
                yield event, t

        with self.assertRaises(Counterexample):
            check(replace(spec, edges=mutate_schema))

    def test_read_failure_is_not_an_empty_result(self):
        spec = next(m for m in specs() if m.name == "read-state")

        def empty_failure(s):
            for event, t in spec.edges(s):
                if event == "fail":
                    t = ("loaded", 0)
                yield event, t

        with self.assertRaisesRegex(Counterexample, "fail:"):
            check(replace(spec, edges=empty_failure))

    def test_detail_advance_and_failure_clear_old_payload(self):
        spec = next(m for m in specs() if m.name == "detail-view")

        def keep_old(s):
            for event, t in spec.edges(s):
                if event in ("advance", "fail"):
                    t = (t[0], s[1], t[2], t[3])
                yield event, t

        with self.assertRaisesRegex(Counterexample, "advance:"):
            check(replace(spec, edges=keep_old))

    def test_slot_release_with_pending_work_must_wake(self):
        spec = next(m for m in specs() if m.name == "wake")

        def silent(s):
            for event, t in spec.edges(s):
                if event == "yield":
                    t = ("free", s[1], "none")
                yield event, t

        with self.assertRaisesRegex(Counterexample, "yield:"):
            check(replace(spec, edges=silent))
