"""Execute Grafana expressions against two independent, live scrapers."""
import json
import os
import subprocess
import tempfile
import time
import urllib.error
import urllib.parse
import urllib.request
from contextlib import ExitStack
from pathlib import Path

import yaml


def start(*args):
    process = subprocess.Popen(args, cwd=work)
    stack.callback(process.wait, timeout=15)
    stack.callback(process.terminate)
    return process


def query(port, expr):
    params = urllib.parse.urlencode({"query": expr})
    with urllib.request.urlopen(f"http://127.0.0.1:{port}/api/v1/query?{params}", timeout=5) as response:
        return json.load(response)["data"]["result"]


def wait_for_scrapes(port, process):
    for _ in range(90):
        assert process.poll() is None, "scraper exited"
        try:
            series = query(port, 'count_over_time(magickuma_reader_current[1m])')
            if series and float(series[0]["value"][1]) >= 4 and query(port, "magickuma_reader_current == 1"):
                return
        except urllib.error.URLError:
            pass
        time.sleep(1)
    raise RuntimeError(f"No healthy scrapes on {port}")


def verify(port):
    for dashboard in examples.glob("*.json"):
        for panel in json.loads(dashboard.read_text())["panels"]:
            for target in panel["targets"]:
                expr = target["expr"].replace("$job", "magickuma").replace("$instance", ".*")
                assert query(port, expr), (port, expr)
    for group in yaml.safe_load(rules.read_text())["groups"]:
        for alert in group["rules"]:
            result = query(port, alert["expr"])
            # A configured client that never published is the only active alert.
            assert bool(result) == (alert["alert"] == "MagicKumaPublicationStale"), alert
    print(f"All dashboard and alert expressions passed on {port}")


examples = Path("examples/observability").resolve()
rules = examples / "alerts.yml"
subprocess.run(["promtool", "check", "rules", rules], check=True)
subprocess.run(["vmalert", "-dryRun", f"-rule={rules}"], check=True)
binary = Path("magickuma").resolve()
with ExitStack() as stack:
    work = Path(stack.enter_context(tempfile.TemporaryDirectory()))
    os.environ["AUTOKUMA__DATA_PATH"] = str(work)
    subprocess.run([binary, "token", "generate", "-token-file", work/"token", "-hash-file", work/"hash"], check=True)
    config = work/"config.json"
    config.write_text(json.dumps({
        "stateDir": str(work/"state"), "readerDir": str(work/"reader"),
        "generatedFile": str(work/"out/snapshot.json"),
        "clients": {"web": {"tokenHashFiles": [str(work/"hash")]}}
    }))
    subprocess.run([binary, "init", "-config", config], check=True)
    start(binary, "serve", "-config", config)
    # This test exercises supervision. The separate live job runs real AutoKuma.
    program = work/"child"
    program.write_text("#!/bin/sh\nexec sleep 300\n")
    program.chmod(0o700)
    start(binary, "run-autokuma", "-work-dir", work/"reader", "-program", program,
          "-snapshot", work/"out/snapshot.json")
    (work/"scrape.yml").write_text("""
global:
  scrape_interval: 1s
  scrape_timeout: 900ms
scrape_configs:
  - job_name: magickuma
    static_configs:
      - targets: ['127.0.0.1:8085']
""")
    prom = start("prometheus", "--config.file=scrape.yml", "--web.listen-address=127.0.0.1:9090")
    vm = start("victoria-metrics", "-promscrape.config=scrape.yml", "-httpListenAddr=127.0.0.1:8428",
               "-selfScrapeInterval=0s", "-search.latencyOffset=0s")
    for port, process in [(9090, prom), (8428, vm)]:
        wait_for_scrapes(port, process)
        verify(port)
