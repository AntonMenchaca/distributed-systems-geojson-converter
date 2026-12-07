import csv

import pytest

import p3_lease_chart

ATTEMPT_COLUMNS = ["run_id", "job_id", "epoch", "task_id", "started_at", "ended_at", "outcome", "error_code"]
TASK_COLUMNS = ["task_id", "service", "last_status", "started_at", "stopped_at", "stop_code", "stopped_reason"]


def attempt(job, epoch, task, started, outcome=""):
    return {"run_id": "r", "job_id": job, "epoch": str(epoch), "task_id": task,
            "started_at": f"2026-12-06T{started}Z", "ended_at": "", "outcome": outcome, "error_code": ""}


def task(task_id, stopped=""):
    return {"task_id": task_id, "service": "gc-x-worker", "last_status": "STOPPED" if stopped else "RUNNING",
            "started_at": "2026-12-06T11:00:00.000Z", "stopped_at": f"2026-12-06T{stopped}Z" if stopped else "",
            "stop_code": "", "stopped_reason": ""}


def write(path, columns, rows):
    with path.open("w", newline="") as f:
        w = csv.DictWriter(f, fieldnames=columns)
        w.writeheader()
        w.writerows(rows)


def run_folder(tmp_path, attempts, tasks, finished=()):
    d = tmp_path / "run"
    d.mkdir()
    write(d / "attempts.csv", ATTEMPT_COLUMNS, attempts)
    write(d / "tasks.csv", TASK_COLUMNS, tasks)
    write(d / "jobs.csv", ["job_id", "finished_attempts"],
          [{"job_id": f"j{i}", "finished_attempts": str(n)} for i, n in enumerate(finished)])
    return d


def test_duplicates_count_jobs_converted_more_than_once(tmp_path):
    d = run_folder(tmp_path, [], [], finished=[0, 1, 2, 3, 1])
    assert p3_lease_chart.duplicates(d) == 2


def test_lost_attempts_are_delayed_covered_or_not_restarted(tmp_path):
    died = "12:00:00.000"
    attempts = [
        # a: the task died at 12:00:00 and the retry started 40 s later.
        attempt("a", 1, "T1", "11:59:00.000"), attempt("a", 2, "T2", "12:00:40.000", "SUCCEEDED"),
        # b: a copy was already running elsewhere when the task died, so nothing waited.
        attempt("b", 1, "T1", "11:58:00.000"), attempt("b", 2, "T2", "11:59:30.000", "SUCCEEDED"),
        # c: lost with no later attempt: still waiting when the run ended.
        attempt("c", 1, "T1", "11:59:10.000"),
        # d: no outcome, but its task never stopped (still running at the end): not lost.
        attempt("d", 1, "T2", "11:59:00.000"), attempt("d", 2, "T2", "12:05:00.000"),
        # e: finished before the task died: not lost.
        attempt("e", 1, "T1", "11:50:00.000", "SUCCEEDED"),
    ]
    d = run_folder(tmp_path, attempts, [task("T1", died), task("T2")])
    lost = p3_lease_chart.lost_attempts(d)
    assert lost["delays"] == [pytest.approx(40.0)]
    assert lost["covered"] == 1
    assert lost["not_restarted"] == 1


def test_attempt_that_started_after_the_task_stopped_is_not_lost(tmp_path):
    # tasks.csv can list a task that stopped before the attempt started only through a bad join; skip it.
    attempts = [attempt("a", 1, "T1", "12:01:00.000"), attempt("a", 2, "T2", "12:02:00.000", "SUCCEEDED")]
    d = run_folder(tmp_path, attempts, [task("T1", "12:00:00.000"), task("T2")])
    assert p3_lease_chart.lost_attempts(d) == {"delays": [], "covered": 0, "not_restarted": 0}


def test_summary_pools_lost_attempts_over_a_modes_runs(tmp_path):
    one = run_folder(tmp_path, [attempt("a", 1, "T1", "11:59:00.000"), attempt("a", 2, "T2", "12:00:20.000", "SUCCEEDED")],
                     [task("T1", "12:00:00.000"), task("T2")], finished=[1])
    two_dir = tmp_path / "two"
    two_dir.mkdir()
    write(two_dir / "attempts.csv", ATTEMPT_COLUMNS,
          [attempt("b", 1, "T1", "11:59:00.000"), attempt("b", 2, "T2", "12:01:00.000", "SUCCEEDED")])
    write(two_dir / "tasks.csv", TASK_COLUMNS, [task("T1", "12:00:00.000"), task("T2")])
    write(two_dir / "jobs.csv", ["job_id", "finished_attempts"], [{"job_id": "b", "finished_attempts": "2"}])

    s = p3_lease_chart.summarize({"heartbeat": [one, two_dir]})
    assert sorted(s["heartbeat"]["delays"]) == [pytest.approx(20.0), pytest.approx(60.0)]
    assert s["heartbeat"]["duplicates"] == [0, 1]


def test_main_leaves_out_a_mode_with_no_runs(tmp_path, capsys):
    d = run_folder(tmp_path, [], [], finished=[0])
    out = tmp_path / "t.png"
    assert p3_lease_chart.main(["--fixed-30s", str(d), "--heartbeat", str(d), "--fixed-12h", "--out", str(out)]) == 0
    printed = capsys.readouterr().out
    assert "fixed-30s" in printed and "heartbeat" in printed and "fixed-12h" not in printed
    assert out.exists()


def test_main_refuses_a_run_folder_without_attempts(tmp_path, capsys):
    assert p3_lease_chart.main(["--heartbeat", str(tmp_path / "nope"), "--fixed-30s", "--no-figure"]) == 2
    assert "no attempts.csv" in capsys.readouterr().err
