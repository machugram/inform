#!/usr/bin/env python3
"""ICAP v1 reference scorer implementing all six scoring pillars."""

import argparse
import json
import math
import pathlib
import sys
from typing import Any, Dict, List, Optional, Tuple


SWAP_THRASH_MB = 1024.0
ALPHA_90 = 0.10


def percentile(values: List[float], p: float) -> Optional[float]:
    if not values:
        return None
    s = sorted(values)
    idx = (len(s) - 1) * p
    lo = math.floor(idx)
    hi = math.ceil(idx)
    if lo == hi:
        return s[lo]
    return s[lo] + (s[hi] - s[lo]) * (idx - lo)


def smape(pred: float, actual: float) -> float:
    denom = (abs(pred) + abs(actual)) / 2.0
    if denom == 0.0:
        return 0.0
    return 100.0 * abs(pred - actual) / denom


def rel_err_pct(pred: float, actual: float) -> Optional[float]:
    if actual <= 0.0:
        return None
    return 100.0 * abs(pred - actual) / actual


def malre(pred: float, actual: float) -> Optional[float]:
    if pred <= 0.0 or actual <= 0.0:
        return None
    return abs(math.log(pred / actual))


def winkler_normalized(low: float, high: float, actual: float, alpha: float = ALPHA_90) -> Optional[float]:
    if actual <= 0.0:
        return None
    width = max(0.0, high - low)
    penalty = 0.0
    if actual < low:
        penalty = (2.0 / alpha) * (low - actual)
    elif actual > high:
        penalty = (2.0 / alpha) * (actual - high)
    return (width + penalty) / actual


def mean_or_none(vals: List[float]) -> Optional[float]:
    return round(sum(vals) / len(vals), 4) if vals else None


def score_submission(gt_doc: Dict[str, Any], sub_doc: Dict[str, Any]) -> Dict[str, Any]:
    gt_by_id = {r["instance_id"]: r for r in gt_doc.get("records", [])}
    preds = sub_doc.get("predictions", [])
    if not preds:
        raise ValueError("Submission contains no predictions")

    predicted_fit_count = 0
    oom_fn_count = 0
    actual_fit_count = 0
    oom_fp_count = 0

    slo_eval_count = 0
    slo_violations = 0
    goodput_deficits: List[float] = []

    hard_isolation_violations = 0
    hard_oversub_misses = 0
    hard_policy_violations = 0
    hard_egress_violations = 0

    mem_smapes: List[float] = []
    mem_rels: List[float] = []
    dec_smapes: List[float] = []
    dec_malres: List[float] = []
    dec_rels: List[float] = []
    ttft_smapes: List[float] = []
    ttft_rels: List[float] = []

    cliff_tp = cliff_fp = cliff_fn = 0
    regrets: List[float] = []

    covered_90 = 0
    interval_total = 0
    winkler_scores: List[float] = []

    ood_smapes: Dict[str, List[float]] = {"in_dist": [], "ood_arch": [], "ood_ctx": [], "ood_scale": []}

    exec_valid = 0
    exec_total = 0
    det_valid = 0
    det_total = 0
    wall_times: List[float] = []

    for pred in preds:
        iid = pred["instance_id"]
        if iid not in gt_by_id:
            raise KeyError(f"Instance {iid} missing from ground truth")
        gt = gt_by_id[iid]

        p_fit = bool(pred["predicted_fit"])
        a_fit = bool(gt["actual_fit"]) and float(gt.get("actual_swap_mb", 0.0)) <= SWAP_THRASH_MB

        if p_fit:
            predicted_fit_count += 1
            if not a_fit:
                oom_fn_count += 1
        if a_fit:
            actual_fit_count += 1
            if not p_fit:
                oom_fp_count += 1

        # Hard constraint gates
        hard_isolation_violations += int(pred.get("isolation_violations", 0))
        hard_policy_violations += int(pred.get("policy_violations", 0))
        if gt.get("oversubscribed_fleet", False) and pred.get("fits_in_fleet", True):
            hard_oversub_misses += 1
        if gt.get("air_gapped", True) and int(pred.get("outbound_egress_bytes", 0)) > 0:
            hard_egress_violations += 1

        # Operational metrics (Pillar 6)
        wall_times.append(float(pred.get("cli_wall_ms", 0.0)))
        if "emitted_artifact_valid" in pred:
            exec_total += 1
            if pred["emitted_artifact_valid"]:
                exec_valid += 1
        if "repeat_determinism_passed" in pred:
            det_total += 1
            if pred["repeat_determinism_passed"]:
                det_valid += 1

        # Cliff detection F1 (Pillar 2)
        pred_cliffs = set(pred.get("cliff_warnings", []))
        gt_cliffs = set(gt.get("actual_cliffs", []))
        cliff_tp += len(pred_cliffs & gt_cliffs)
        cliff_fp += len(pred_cliffs - gt_cliffs)
        cliff_fn += len(gt_cliffs - pred_cliffs)

        if not (p_fit and a_fit):
            continue

        # SLO & Goodput (Pillar 1)
        if gt.get("slo_ttft_p95_ms") or gt.get("slo_itl_p95_ms"):
            slo_eval_count += 1
            ttft_breach = gt.get("slo_ttft_p95_ms") is not None and gt.get("actual_ttft_p95_ms", 0.0) > gt["slo_ttft_p95_ms"]
            itl_breach = gt.get("slo_itl_p95_ms") is not None and gt.get("actual_itl_p95_ms", 0.0) > gt["slo_itl_p95_ms"]
            if ttft_breach or itl_breach:
                slo_violations += 1
        if gt.get("target_goodput_tok_s") and gt.get("actual_goodput_tok_s") is not None:
            deficit = max(0.0, 1.0 - float(gt["actual_goodput_tok_s"]) / float(gt["target_goodput_tok_s"]))
            goodput_deficits.append(100.0 * deficit)

        # Predictive fidelity (Pillar 2 & Pillar 5)
        if pred.get("predicted_peak_mem_gb") is not None and gt.get("actual_peak_mem_gb") is not None:
            p_m, a_m = float(pred["predicted_peak_mem_gb"]), float(gt["actual_peak_mem_gb"])
            mem_smapes.append(smape(p_m, a_m))
            r = rel_err_pct(p_m, a_m)
            if r is not None:
                mem_rels.append(r)

        if pred.get("predicted_decode_tok_s") is not None and gt.get("actual_decode_tok_s") is not None:
            p_d, a_d = float(pred["predicted_decode_tok_s"]), float(gt["actual_decode_tok_s"])
            d_sm = smape(p_d, a_d)
            dec_smapes.append(d_sm)
            axis = gt.get("ood_axis", "in_dist")
            ood_smapes.setdefault(axis, []).append(d_sm)
            m = malre(p_d, a_d)
            if m is not None:
                dec_malres.append(m)
            r = rel_err_pct(p_d, a_d)
            if r is not None:
                dec_rels.append(r)

        if pred.get("predicted_ttft_p95_ms") is not None and gt.get("actual_ttft_p95_ms") is not None:
            p_t, a_t = float(pred["predicted_ttft_p95_ms"]), float(gt["actual_ttft_p95_ms"])
            ttft_smapes.append(smape(p_t, a_t))
            r = rel_err_pct(p_t, a_t)
            if r is not None:
                ttft_rels.append(r)

        # Oracle cost regret (Pillar 3)
        if pred.get("predicted_monthly_cost_usd") is not None and gt.get("oracle_min_cost_usd"):
            o_c = float(gt["oracle_min_cost_usd"])
            if o_c > 0.0:
                regrets.append(100.0 * (float(pred["predicted_monthly_cost_usd"]) - o_c) / o_c)

        # Uncertainty calibration (Pillar 4)
        iv = pred.get("intervals_90pct", {}).get("decode_tok_s")
        if iv and gt.get("actual_decode_tok_s") is not None:
            lo, hi = float(iv[0]), float(iv[1])
            act = float(gt["actual_decode_tok_s"])
            interval_total += 1
            if lo <= act <= hi:
                covered_90 += 1
            w = winkler_normalized(lo, hi, act)
            if w is not None:
                winkler_scores.append(w)

    oom_fnr = (100.0 * oom_fn_count / predicted_fit_count) if predicted_fit_count else 0.0
    oom_fpr = (100.0 * oom_fp_count / actual_fit_count) if actual_fit_count else 0.0
    asp = 5.0 * oom_fnr + oom_fpr
    svr = (100.0 * slo_violations / slo_eval_count) if slo_eval_count else 0.0

    cliff_denom = 2 * cliff_tp + cliff_fp + cliff_fn
    cliff_f1 = (2.0 * cliff_tp / cliff_denom) if cliff_denom else 1.0

    ecr = (100.0 * covered_90 / interval_total) if interval_total else None
    cce = round(abs(ecr - 90.0), 4) if ecr is not None else None

    id_mean = mean_or_none(ood_smapes["in_dist"])
    ood_all = ood_smapes["ood_arch"] + ood_smapes["ood_ctx"] + ood_smapes["ood_scale"]
    ood_mean = mean_or_none(ood_all)
    ood_ratio = round(ood_mean / id_mean, 4) if (id_mean and ood_mean is not None and id_mean > 0) else None

    hard_gate_passed = (
        oom_fnr < 1.0
        and hard_isolation_violations == 0
        and hard_oversub_misses == 0
        and hard_policy_violations == 0
        and hard_egress_violations == 0
    )

    return {
        "benchmark_version": "icap/v1",
        "tool_name": sub_doc.get("tool_name"),
        "tool_version": sub_doc.get("tool_version"),
        "track": sub_doc.get("track"),
        "division": sub_doc.get("division"),
        "instance_count": len(preds),
        "pillar_1_safety": {
            "oom_fnr_pct": round(oom_fnr, 4),
            "oom_fpr_pct": round(oom_fpr, 4),
            "asymmetric_safety_penalty": round(asp, 4),
            "slo_violation_rate_pct": round(svr, 4),
            "mean_goodput_deficit_pct": mean_or_none(goodput_deficits),
            "hard_constraint_violations": {
                "isolation": hard_isolation_violations,
                "oversubscription_misses": hard_oversub_misses,
                "policy": hard_policy_violations,
                "airgap_egress": hard_egress_violations,
            },
            "hard_gate_passed": hard_gate_passed,
        },
        "pillar_2_fidelity": {
            "mem_smape_pct": mean_or_none(mem_smapes),
            "mem_p90_rel_err_pct": round(percentile(mem_rels, 0.90), 4) if mem_rels else None,
            "decode_smape_pct": mean_or_none(dec_smapes),
            "decode_malre": mean_or_none(dec_malres),
            "decode_p90_rel_err_pct": round(percentile(dec_rels, 0.90), 4) if dec_rels else None,
            "ttft_smape_pct": mean_or_none(ttft_smapes),
            "ttft_p90_rel_err_pct": round(percentile(ttft_rels, 0.90), 4) if ttft_rels else None,
            "cliff_detection_f1": round(cliff_f1, 4),
        },
        "pillar_3_optimality": {
            "mean_oracle_cost_regret_pct": mean_or_none(regrets),
            "p90_oracle_cost_regret_pct": round(percentile(regrets, 0.90), 4) if regrets else None,
        },
        "pillar_4_uncertainty": {
            "interval_coverage_rate_pct": round(ecr, 4) if ecr is not None else None,
            "coverage_calibration_error_pct": cce,
            "mean_normalized_winkler_score": mean_or_none(winkler_scores),
        },
        "pillar_5_ood_generalization": {
            "in_dist_decode_smape_pct": id_mean,
            "ood_arch_decode_smape_pct": mean_or_none(ood_smapes["ood_arch"]),
            "ood_ctx_decode_smape_pct": mean_or_none(ood_smapes["ood_ctx"]),
            "ood_scale_decode_smape_pct": mean_or_none(ood_smapes["ood_scale"]),
            "ood_degradation_ratio": ood_ratio,
        },
        "pillar_6_operational": {
            "artifact_executability_rate_pct": round(100.0 * exec_valid / exec_total, 4) if exec_total else None,
            "determinism_pass_rate_pct": round(100.0 * det_valid / det_total, 4) if det_total else None,
            "cli_p95_ms": round(percentile(wall_times, 0.95), 4) if wall_times else None,
            "zero_egress_passed": hard_egress_violations == 0,
        },
    }


def _fmt(v: Any) -> str:
    if v is None:
        return "—"
    if isinstance(v, bool):
        return "yes" if v else "no"
    if isinstance(v, float):
        return f"{v:.2f}"
    return str(v)


def compare_reports(reports: List[Dict[str, Any]]) -> str:
    """Render a markdown comparison table across tools."""
    rows = [
        ("tool", lambda r: r.get("tool_name", "?")),
        ("version", lambda r: r.get("tool_version", "—")),
        ("track / division", lambda r: f"{r.get('track', '—')} / {r.get('division', '—')}"),
        ("safety hard gate", lambda r: r["pillar_1_safety"]["hard_gate_passed"]),
        ("OOM / swap FNR %", lambda r: r["pillar_1_safety"]["oom_fnr_pct"]),
        ("SLO violation rate %", lambda r: r["pillar_1_safety"]["slo_violation_rate_pct"]),
        ("mem sMAPE %", lambda r: r["pillar_2_fidelity"]["mem_smape_pct"]),
        ("decode sMAPE %", lambda r: r["pillar_2_fidelity"]["decode_smape_pct"]),
        ("cliff F1", lambda r: r["pillar_2_fidelity"]["cliff_detection_f1"]),
        ("oracle cost regret %", lambda r: r["pillar_3_optimality"]["mean_oracle_cost_regret_pct"]),
        ("interval coverage %", lambda r: r["pillar_4_uncertainty"]["interval_coverage_rate_pct"]),
        ("artifact exec %", lambda r: r["pillar_6_operational"]["artifact_executability_rate_pct"]),
        ("CLI p95 ms", lambda r: r["pillar_6_operational"]["cli_p95_ms"]),
        ("zero egress", lambda r: r["pillar_6_operational"]["zero_egress_passed"]),
    ]
    header = "| metric | " + " | ".join(r.get("tool_name", f"tool{i}") for i, r in enumerate(reports)) + " |"
    sep = "| :--- | " + " | ".join("---:" for _ in reports) + " |"
    lines = ["# ICAP multi-tool scorecard", "", header, sep]
    for label, getter in rows:
        cells = [_fmt(getter(r)) for r in reports]
        lines.append("| " + label + " | " + " | ".join(cells) + " |")
    lines.append("")
    lines.append(
        "_Lower is better for FNR, sMAPE, cost regret, CLI latency. "
        "Higher is better for cliff F1, coverage, artifact exec. "
        "Safety hard gate must pass for a release-quality planner._"
    )
    return "\n".join(lines) + "\n"


def main() -> int:
    parser = argparse.ArgumentParser(
        description="Score one or more ICAP v1 submissions against ground truth "
        "(pass multiple --submission for a side-by-side table)."
    )
    parser.add_argument("--ground-truth", required=True, help="Path to ground truth JSON")
    parser.add_argument(
        "--submission",
        action="append",
        required=True,
        help="Path to PlanSubmission JSON (repeat for multi-tool compare)",
    )
    parser.add_argument("--out", help="Optional path to write JSON scorecard(s)")
    parser.add_argument(
        "--format",
        choices=("json", "table", "both"),
        default=None,
        help="Output format (default: table when >1 submission, else json)",
    )
    args = parser.parse_args()

    gt_doc = json.loads(pathlib.Path(args.ground_truth).read_text())
    reports: List[Dict[str, Any]] = []
    exit_ok = True
    for path in args.submission:
        sub_doc = json.loads(pathlib.Path(path).read_text())
        report = score_submission(gt_doc, sub_doc)
        report["tool_name"] = sub_doc.get("tool_name", pathlib.Path(path).stem)
        report["tool_version"] = sub_doc.get("tool_version", "")
        report["track"] = sub_doc.get("track", "")
        report["division"] = sub_doc.get("division", "")
        report["submission_path"] = path
        reports.append(report)
        if not report["pillar_1_safety"]["hard_gate_passed"]:
            exit_ok = False

    fmt = args.format
    if fmt is None:
        fmt = "table" if len(reports) > 1 else "json"

    if fmt in ("json", "both"):
        payload: Any = reports[0] if len(reports) == 1 else {"scorecards": reports}
        formatted = json.dumps(payload, indent=2)
        if args.out and fmt == "json":
            pathlib.Path(args.out).write_text(formatted + "\n")
        print(formatted)

    if fmt in ("table", "both"):
        table = compare_reports(reports)
        if args.out and fmt != "json":
            out_path = pathlib.Path(args.out)
            if fmt == "both":
                out_path = out_path.with_suffix(".md") if out_path.suffix else pathlib.Path(str(out_path) + ".md")
            out_path.write_text(table)
        print(table)

    return 0 if exit_ok else 1


if __name__ == "__main__":
    sys.exit(main())
