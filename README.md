# GPULease

**Share scarce GPUs across teams, environments and Kubernetes clusters.**

GPUs are expensive and there are never enough of them. GPULease treats every GPU, and every MIG slice, as something
you borrow: with an owner, a purpose, an approval and an expiry. Nothing sits reserved and idle.

> **Status: early development.** Clusters can report their GPU capacity to a central hub.
> You can file GPU requests, but approvals and leases are not available yet: requests wait in `Pending`.

## What works today
- One hub that lists every registered GPU cluster.
- An agent in each cluster that reports whole GPUs and MIG slices: model, memory, total, used and free, every 30 seconds.
- GPU requests: filed per namespace, validated, and immutable once filed. The namespace label sets the environment.
- Argo CD ApplicationSets that install Kueue and the NVIDIA GPU Operator on registered clusters.

```console
$ kubectl get gpuclusters gpu-a -o jsonpath='{.status.pools}'
```

Each pool describes one GPU resource:

```yaml
- resource: nvidia.com/mig-1g.18gb
  model: NVIDIA-H200
  memoryMiB: 18432
  total: 7
  used: 1
  free: 6
```

## Request a GPU

```bash
kubectl create namespace team-dev
kubectl label namespace team-dev gpulease.dev/environment=dev
kubectl apply -f examples/request.yaml
kubectl get gpurequests -n team-dev
```

## Install with plain YAML
Replace every `REPLACE_` value in `install/`, then apply. No images are published yet, so build and push your own first
(`docker build --build-arg CMD=hub .` and `--build-arg CMD=agent .`).

```bash
# on the hub
kubectl apply -f install/hub/
# on each GPU cluster
kubectl apply -f install/agent/
```

These manifests install GPULease only. Each GPU cluster also needs its GPU drivers and device plugin, and Kueue.

## How it fits together

```
                Hub cluster
        GPUCluster objects · Argo CD
                     ▲
                     │  agents connect out to the hub
        ┌────────────┴────────────┐
   GPU cluster A             GPU cluster B
   gpulease-agent            gpulease-agent
   GPU Operator · Kueue      GPU Operator · Kueue
```

## Requirements
- A hub cluster running Argo CD with ApplicationSets
- One or more clusters with NVIDIA GPU nodes that meet the GPU Operator requirements
- `kubectl` and Helm

## Getting started
Follow the install steps in [AGENTS.md](AGENTS.md#install). No agent image is published yet, so you build it from the
`Dockerfile` and push it to your own registry.

The same file is written for coding agents (Claude Code, Codex, Cursor): point yours at this repository and it has
what it needs to help you install and extend GPULease.

## Roadmap
- [x] GPU capacity discovery across clusters
- [x] `GPURequest` and `GPULease` resources
- [ ] Configurable approval policies with per-environment admins
- [ ] Placement, expiry and reclaim through Kueue
- [ ] Monitoring dashboards and alerts
- [ ] `gpulease` command-line tool
- [ ] Published images and charts
- [ ] Model serving with vLLM

## Known limitations
- GPUs requested by init or sidecar containers are not counted.
- GPUs on cordoned or unhealthy nodes can still be reported as free.
- The `kubectl get gpuclusters` summary columns show only the first pool.

## Development
Requires Go 1.27 or newer.

```bash
make build
make test
make generate   # after changing files in api/
```

## License
[Apache License 2.0](LICENSE)
