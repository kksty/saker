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
        # Trigger on a real reachable edge. In particular the settlement
        # mutant cannot fire until a real park has been committed.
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
            "pause-view": ("read", lambda s, t: (*t[:2], t[1])),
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
        # Refresh and replacement may both happen before a save. Losing an
        # open draft on refresh must fail even when no goal is left to show.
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
