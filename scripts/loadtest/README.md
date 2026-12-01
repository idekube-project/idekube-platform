# IDEKube Stress-Test & Observability Lab (`scripts/loadtest`)

Reproducible 5-VM Proxmox VE + KWOK stress-test lab designed to verify IDEKube Platform at:
- **10,000 students**, **100 teachers**, **100 courses** (plus single-service-account LMS mode)
- **2,000 DAU** mixed API & Envoy gateway traffic
- **5,000 concurrent running workspaces** & **15,000–20,000 Bound PVCs** in real `kube-apiserver` + `etcd`
- **2,000 workspace starts within 5 minutes** (`>= 6.67 starts/s` sustained)
- **5-pillar observability verification** (Metrics, Logs, Traces, Audit, Meters) with zero backfire and zero missed scrapes across replicas

## Configuration

All host-specific parameters and secrets live strictly in git-ignored `.env.local`. Never commit real hostnames, IPs, or passwords.

1. Copy `.env.local.example` to `.env.local` (or append the `PVE_*` / `LOADTEST_*` section).
2. Set `PVE_HOST`, `PVE_USER`, `PVE_NODE`, `PVE_TEMPLATE_ID`, `PVE_STORAGE`, bridges, and random testbed passwords (`LOADTEST_PG_PASSWORD`, `LOADTEST_VALKEY_PASSWORD`, `LOADTEST_GRAFANA_PASSWORD`).

## Topology (VMID `PVE_VMID_BASE..+4`, tag `idekube-loadtest`)

| Offset | Name | vCPU | RAM | Disk | Role |
|---:|---|---:|---:|---:|---|
| `+0` | `ik-data` | 4 | 16 GiB | 80 GiB | PostgreSQL 17 (`pg_stat_statements`, `postgres_exporter`), Valkey 8 (`redis_exporter`), local OCI registry (`:5000`) |
| `+1` | `ik-cp` | 6 | 16 GiB | 60 GiB | k3s control-plane cluster (`ingress-nginx`, Helm, ready for multi-replica `idekube-platform`) |
| `+2` | `ik-worker-kwok` | 8 | 32 GiB | 80 GiB | Tuned k3s + embedded etcd + KWOK + 50 virtual nodes (`idekube.io/pool=kwok`) + instant `kwok-sfs` PVC binder + `kwok-sim-responder` (mTLS sidecar `:7071`, echo `:8888`, mock kubelet `:10255` via AnyIP) |
| `+3` | `ik-obs` | 4 | 16 GiB | 60 GiB | Isolated 5-pillar observability stack: Prometheus v3 (exemplars), Grafana, OTel Collector (tail sampling), Tempo, Loki + Alloy |
| `+4` | `ik-loadgen` | 4 | 8 GiB | 40 GiB | Off-SUT load driver, Go toolchain, `kubectl`/`helm`, and `idekube-loadgen` harness |

## Usage

```bash
# 1. Provision the 5 lab VMs on PVE (non-destructive to any non-lab VM)
./scripts/loadtest/pve-up.sh

# 2. Bootstrap all 5 VMs in parallel and run the 50-node / 100-StatefulSet+PVC smoke test
./scripts/loadtest/bootstrap-all.sh

# Or bootstrap individual nodes:
./scripts/loadtest/bootstrap-data.sh
./scripts/loadtest/bootstrap-cp.sh
./scripts/loadtest/bootstrap-worker-kwok.sh
./scripts/loadtest/bootstrap-obs.sh
./scripts/loadtest/bootstrap-loadgen.sh

# 3. Re-run the KWOK + preflight smoke verification anytime
./scripts/loadtest/smoke-kwok.sh

# 4. Build, push and deploy multi-replica idekube-platform (ik-cp) & idekube-worker (ik-worker-kwok)
./scripts/loadtest/deploy-idekube.sh

# 5. Run the full scale + 5-pillar observability suite (seed -> burst-1a -> burst-1b -> soak -> chaos-verify)
#    and collect evidence into tmp/loadtest-runs/<run-id>/
./scripts/loadtest/run-suite.sh           # full scale (10k students, 18k PVCs, 2k/5m burst, 5k running soak)
./scripts/loadtest/run-suite.sh --quick   # abbreviated smoke-scale pass

# 6. Safely destroy ONLY VMs carrying tag idekube-loadtest
./scripts/loadtest/pve-down.sh
```
