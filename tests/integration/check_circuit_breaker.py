"""Exercise both Istio connection pools through an injected Fortio client.

No third-party Python dependencies. Requires kubectl, the task 5 manifests,
and an explicit kubeconfig/context to avoid touching an unrelated cluster.
"""

import argparse
from datetime import datetime, timezone
import json
from pathlib import Path
import subprocess


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--kubeconfig", required=True)
    parser.add_argument("--context", required=True)
    parser.add_argument("--output", default="tmp/task5/results")
    args = parser.parse_args()
    output = Path(args.output)
    output.mkdir(parents=True, exist_ok=True)
    kubectl = ["kubectl", "--kubeconfig", args.kubeconfig, "--context", args.context,
               "-n", "cinemaabyss"]

    def run(*command, capture=False):
        result = subprocess.run(kubectl + list(command), capture_output=True,
                                text=True, encoding="utf-8", errors="replace", timeout=120)
        if result.returncode:
            raise RuntimeError(f"kubectl failed: {' '.join(command)}\n{result.stdout}\n{result.stderr}")
        return result if capture else result.stdout

    pods = json.loads(run("get", "pods", "-l", "app=fortio", "-o", "json"))["items"]
    ready = [p for p in pods if any(c["type"] == "Ready" and c["status"] == "True"
                                   for c in p["status"].get("conditions", []))]
    if len(ready) != 1:
        raise RuntimeError("Expected exactly one Ready Fortio pod")
    pod = ready[0]["metadata"]["name"]
    containers = ready[0]["spec"].get("initContainers", []) + ready[0]["spec"]["containers"]
    if not any(c["name"] == "istio-proxy" for c in containers):
        raise RuntimeError("Fortio must have an Istio proxy")

    def envoy(endpoint):
        return run("exec", pod, "-c", "istio-proxy", "--", "pilot-agent", "request", "GET", endpoint)

    def counters(cluster, filename):
        # Read only this outbound cluster, not unrelated ingress/backend metrics.
        # Istio may append ';' to the cluster's statistics prefix.
        lines = [line.replace(f"cluster.{cluster};.", f"cluster.{cluster}.")
                 for line in envoy("stats").splitlines()
                 if line.startswith((f"cluster.{cluster}.", f"cluster.{cluster};."))]
        if not lines:
            raise RuntimeError(f"No Envoy counters for {cluster}")
        (output / filename).write_text("\n".join(lines) + "\n", encoding="utf-8")
        return {line.rsplit(": ", 1)[0].split(f"cluster.{cluster}.", 1)[1]: int(line.rsplit(": ", 1)[1])
                for line in lines if line.rsplit(": ", 1)[1].isdigit()}

    dump = json.loads(envoy("config_dump"))
    clusters = [item["cluster"] for config in dump["configs"]
                for item in config.get("dynamic_active_clusters", [])]
    report = {"timestamp": datetime.now(timezone.utc).isoformat(), "context": args.context,
              "namespace": "cinemaabyss", "fortio_pod": pod, "services": {}}
    for service, port in [("monolith", 8080), ("movies-service", 8081)]:
        cluster = f"outbound|{port}||{service}.cinemaabyss.svc.cluster.local"
        configured = next(c for c in clusters if c["name"] == cluster)
        thresholds = configured["circuit_breakers"]["thresholds"][0]
        for limit in ("max_connections", "max_pending_requests", "max_requests"):
            if int(thresholds[limit]) != 1:
                raise AssertionError(f"{service}: {limit} != 1; DestinationRule is not applied")
        (output / f"{service}-config.json").write_text(json.dumps({
            "cluster": cluster, "circuit_breakers": configured["circuit_breakers"],
            "outlier_detection": configured.get("outlier_detection"),
            "transport_socket_matches": configured.get("transport_socket_matches"),
        }, indent=2) + "\n", encoding="utf-8")
        service_report = {"thresholds": thresholds}
        for phase, concurrency, count in [("baseline", 1, 20), ("load", 50, 500), ("recovery", 1, 20)]:
            before = counters(cluster, f"{service}-{phase}-before.txt")
            command = ["fortio", "load", "-c", str(concurrency), "-qps", "0", "-n", str(count),
                       "-allow-initial-errors", "-loglevel", "Warning", "-json", "-",
                       f"http://{service}:{port}/api/movies"]
            print(f"{service} / {phase}: {' '.join(command)}", flush=True)
            raw = run("exec", pod, "-c", "fortio", "--", *command, capture=True)
            (output / f"{service}-{phase}.txt").write_text(raw.stderr, encoding="utf-8")
            result = json.loads(raw.stdout)
            (output / f"{service}-{phase}.json").write_text(json.dumps(result, indent=2) + "\n", encoding="utf-8")
            after = counters(cluster, f"{service}-{phase}-after.txt")
            codes = result["RetCodes"]
            overflow = after.get("upstream_rq_pending_overflow", 0) - before.get("upstream_rq_pending_overflow", 0)
            active_overflow = after.get("upstream_rq_active_overflow", 0) - before.get("upstream_rq_active_overflow", 0)
            service_report[phase] = {"requests": count, "concurrency": concurrency, "codes": codes,
                                     "pending_overflow_delta": overflow,
                                     "active_overflow_delta": active_overflow}
            print(f"  codes={codes}; pending_overflow delta={overflow}; active_overflow delta={active_overflow}", flush=True)
            if sum(codes.values()) != count:
                raise AssertionError(f"{service}/{phase}: incomplete run")
            if phase == "load":
                if not (codes.get("200", 0) > 0 and codes.get("503", 0) > 0 and overflow > 0):
                    raise AssertionError(f"{service}: overload rejection was not demonstrated")
                if set(codes) - {"200", "503"}:
                    raise AssertionError(f"{service}: unexpected backend/transport errors: {codes}")
            elif codes != {"200": count} or overflow or active_overflow:
                raise AssertionError(f"{service}/{phase}: healthy sequential requests failed")
        report["services"][service] = service_report
    logs = run("logs", pod, "-c", "istio-proxy", "--since-time=" + report["timestamp"], "--tail=2000")
    overflow_lines = [line for line in logs.splitlines() if " UO " in line and "upstream_reset_before_response_started{overflow}" in line]
    # Envoy versions may use the shorter 'upstream_overflow' response detail.
    if not overflow_lines:
        overflow_lines = [line for line in logs.splitlines() if " UO " in line]
    samples = []
    for service in report["services"]:
        service_lines = [line for line in overflow_lines if f'||{service}.cinemaabyss.' in line]
        if not service_lines:
            raise AssertionError(f"{service}: no access log with Envoy UO flag")
        samples.extend(service_lines[:3])
    (output / "envoy-overflow-sample.txt").write_text("\n".join(samples) + "\n", encoding="utf-8")
    (output / "summary.json").write_text(json.dumps(report, indent=2) + "\n", encoding="utf-8")
    print("PASS: both services reject overload and recover; results saved in", output)


if __name__ == "__main__":
    main()
