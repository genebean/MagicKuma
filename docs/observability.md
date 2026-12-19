# Observe MagicKuma

Start on the receiver with `sudo magickuma doctor --verbose`. Exit 0 means the configured checks passed. Exit 1 indicates an unhealthy check or a connection failure. Exit 2 indicates incorrect arguments. Use `--json` for automation. The command reads the local administration socket. It never changes state. Check actual monitor results in Kuma separately.

Local doctor and status reports use colored labels on interactive terminals. All meanings are also written out. Set `NO_COLOR=1` to disable styling. JSON, redirected files, pipes and service logs stay plain. Remote status always returns JSON.

## Grafana

1. Add a Grafana **Prometheus** data source for each backend you use. Point it at Prometheus or at the [VictoriaMetrics Prometheus endpoint](https://docs.victoriametrics.com/victoriametrics/integrations/grafana/). Use the built-in Prometheus plugin for both.
2. Scrape the private receiver on the same host with Prometheus, vmagent or VictoriaMetrics. Merge the job below into your existing scrape configuration. Keep metrics behind access controls.
3. Import [Receiver and publishers](../examples/observability/overview.json) and [Generation and reader](../examples/observability/reader.json) under **Dashboards → New → Import**. Select the backend, job and receiver at the top. The same files work with either backend. No VictoriaLogs connection or dashboard plugin is required.

```yaml
scrape_configs:
  - job_name: magickuma
    static_configs:
      - targets: ['127.0.0.1:8085']
```

The first dashboard covers readiness, inventory, overdue publishers, outstanding retirements and request rates over five minutes. The second shows storage, export drift, child starts and the last observed AutoKuma input. A value of 1 means healthy for Ready, Storage OK, Reader up and Current input. Missing data deserves investigation. A new installation needs at least two scrapes for rates.

## Reader evidence

The dedicated NixOS reader enables reporting automatically. For standalone operation set `readerDir` in receiver JSON to the absolute reader `-work-dir`, typically `/run/magickuma-reader`. Use a reader-owned runtime directory with mode 0750 and a shared read group inherited by new files. Keep the reader's persistent ownership data private. Leave this field unset for remote readers. Reader panels then show no data and doctor skips the reader checks.

Every five seconds the supervisor writes a local status file while its child is active. A heartbeat older than 20 seconds is unhealthy. The receiver compares the digest given to the child with the current export. A match cannot prove that AutoKuma parsed the input or reached Kuma. Starts reset with the supervisor and include intentional generation changes. Check service logs to distinguish failures from edits.

## Alerts and logs

Load [alerts.yml](../examples/observability/alerts.yml) through Prometheus rule_files or vmalert's -rule option. Change the job selector if you rename the scrape job. The absence alert assumes at least one receiver. Route notifications through your existing Alertmanager. The [runbook](runbook.md) covers recovery.

The receiver and reader emit structured MagicKuma logs on stderr. Forward their systemd journals with your existing collector. In VictoriaLogs, if your collector preserves the journal unit and raw message, try these LogsQL queries separately.

```text
_SYSTEMD_UNIT:="magickuma-server.service" "request rejected"
_SYSTEMD_UNIT:="magickuma-reader.service" "started reconciler with complete snapshot"
```

Adapt field names to your collector. For JSON-decoded entries filter on the msg field instead. Keep client IDs and digests out of stream labels. Restrict access to upstream logs, which may include destinations. Never send credentials to the dashboard.

## Test the queries

On Linux run `nix develop .#metrics -c bash -ec 'go build -o magickuma ./cmd/magickuma && python3 tests/metrics.py'` in a disposable checkout with free loopback ports 8085, 8428 and 9090. The fixture runs real scrapers against MagicKuma, checks each panel expression and expects only the stale publication alert expression to match. It checks expressions before alert hold times. It does not send notifications.
