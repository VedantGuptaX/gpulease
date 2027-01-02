# GPULease

**Share scarce GPUs across teams, environments and Kubernetes clusters.**

GPUs are expensive and there are never enough of them. GPULease treats every GPU, and every MIG slice, as something
you borrow: with an owner, a purpose, an approval and an expiry. Nothing sits reserved and idle.

> **Status: early development.** Clusters can report their GPU capacity to a central hub.
> Request, approve, run, expire and reclaim work. Monitoring and the command-line tool are not available yet.

## What works today
- One hub that lists every registered GPU cluster.
- An agent in each cluster that reports whole GPUs and MIG slices: model, memory, total, used and free, every 30 seconds.
- GPU requests: filed per namespace, validated, and immutable once filed. The namespace label sets the environment.
- Approval rules you can edit: each request records which environment admins must approve it, and expires if unanswered.
- Roles and signing: environment admins file, approve and reject; members view. The cluster records who did it.
- Placement: an approved request is granted on a cluster with room, and the team's namespace there is limited to what it holds.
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

## Approval rules
One `ApprovalPolicy` named `default` decides who must approve. All matching rules add up, and if none match,
nothing can be approved.

```yaml
approvalTimeout: 24h
wholeGPUThresholdPercent: 85
rules:
  - name: own-environment
    approvers: [own]
  - name: whole-gpu-from-dev
    match: { environments: [dev], wholeGPU: true }
    approvers: [prod]
```

A request counts as a whole GPU when the memory it asks for, together with the namespace's other open slice
requests, reaches the threshold share of one card. If a memory size is unknown, the request waits.
Editing the policy affects new requests only.

```bash
kubectl get gpurequests -A        # the Approvers column shows who must approve
kubectl edit approvalpolicy default
```

The `emergencyReclaim` settings are accepted but not acted on until leases exist.

## Roles and approving
The `RoleMapping` named `default` links your login groups (or users) to roles:

| Role | Can |
|---|---|
| Super admin | Edit the policy and mapping, label namespaces. Cluster administrators by default. |
| Environment admin | File requests in their environment's namespaces; sign where their environment is listed |
| Member | View requests in their environment's namespaces |

```bash
kubectl edit rolemapping default       # use your own group names
kubectl apply -f examples/approval.yaml   # sign as an environment admin
```

Filing a request signs for your own environment. One person signs for one environment only, any rejection
rejects the request, and decisions cannot be changed. The super admin cannot sign for others.

Pending requests are not announced yet: approvers need to check `kubectl get gpurequests -A`.

## Running work on a lease
```bash
kubectl get gpuleases -A      # on the hub: which cluster, and whether it is ready
```
On that cluster, submit jobs to the namespace with the same name as on the hub. A `ResourceQuota` limits it to the
leased GPUs, and Kueue holds further jobs until there is room. Teams need their own login there; the built-in
`edit` role lets them run jobs but not change the limit.

- A namespace that already exists on the GPU cluster is left alone until it is labelled `gpulease.dev/managed=true`.
- Only managed namespaces are limited. Other namespaces can still use GPUs; their usage is counted.
- Deleting a request releases its lease and stops its work.
- Approved requests that do not fit stay `Queued`. Older ones are tried first, but a smaller one may pass a larger one.

## When a lease ends
- The lease shows `Expiring` from 15 minutes before its end (`expiryWarning` in the policy).
- At the end, jobs are paused through Kueue and other GPU pods are deleted, newest first, until usage fits what the
  namespace still holds. Paused jobs resume if the team gets GPUs again.
- Work in a protected environment (`prod` by default) is not stopped: the lease stays, marked overdue, until its
  request is deleted.
- To ask for more time, apply a request with `extends:` (`examples/extension.yaml`). It needs the same approvals and
  is refused if someone is waiting for those GPUs.
- `maxDurations` in the policy limits how long one request or extension may ask for (4 hours for `dev`).
- Pods that were already running when a namespace was handed to GPULease are never stopped.

## Taking capacity back
When a request is `Queued`, its environment admin can apply a `GPUReclaim` (`examples/reclaim.yaml`).

1. The hub picks the leases to take: `dev` first, then `test`, protected environments last, newest first.
2. Each holder's admin approves or rejects with a `GPUApproval`. Any rejection means nothing is taken.
3. After the notice period (15 minutes by default) the leases end and the waiting request is granted.

The super admin may set `force: true` to skip the holders' approval, only if `emergencyReclaim.force.enabled` is on
(it is off by default) and never against a protected environment. Deleting the reclaim during the notice cancels it.

A request that has waited an hour (`holdAfter`) can no longer be passed by newer ones for the same GPUs.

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
- A hub cluster on Kubernetes 1.36 or newer, running Argo CD with ApplicationSets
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
- [x] Configurable approval policies
- [x] Roles, approving and rejecting
- [x] Placement, with quotas and Kueue queues on each cluster
- [x] Lease expiry, release and extension
- [x] Reclaim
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
