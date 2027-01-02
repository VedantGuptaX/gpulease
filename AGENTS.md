# GPULease

Lets teams request, approve and run GPU work across several Kubernetes clusters from one place.

## Status
Early development. What exists today: clusters report GPU capacity to the hub; users can file `GPURequest`s,
which environment admins approve or reject; unanswered ones expire. Approved requests are granted as `GPULease`s
on a cluster with room, and that cluster's agent sets the namespace's GPU quota and Kueue queue.
Not built yet: notifications, emergency reclaim (its rule exists in code, nothing calls it), monitoring, the `gpulease` CLI.
Do not describe or call anything from the second list as if it existed.
Roadmap, next module and open decisions: `CLAUDE.md`.

## Architecture
- **Hub cluster:** holds one `GPUCluster` object per GPU cluster. Argo CD on the hub installs components on GPU clusters.
- **GPU cluster:** NVIDIA GPU Operator, Kueue and the `gpulease-agent`. The agent connects out to the hub; the hub does not call the agent.
- `GPUCluster` (`gpulease.dev/v1alpha1`, cluster-scoped): `status.pools[]` with resource, model, memory, total, used, free, plus `status.lastHeartbeat` every 10s. `external` is usage by namespaces
  GPULease does not manage.

- `GPURequest` (namespaced on the hub): resource, count, duration, purpose, optional cluster. The spec is immutable.
  The environment is read from the namespace label `gpulease.dev/environment`, never from the request.
  Phases: Pending, Queued, Active, Released, Expired, Reclaimed, Rejected.
- `ApprovalPolicy` (cluster-scoped, only `default` is read): additive rules, `approvalTimeout`, `wholeGPUThresholdPercent`,
  `emergencyReclaim`. Approvers are recorded on the request once; later policy edits do not change them. It fails closed:
  no policy, no matching rule or unknown memory leaves the request `Pending`. Rules live in `internal/approval` (pure Go).
  Forced reclaim can never target a protected environment (`prod` if the list is empty).
- `RoleMapping` (cluster-scoped, only `default`): login users and groups to super admin, environment admin, member.
  The hub turns it into RoleBindings (`internal/controller/access.go`); admission policies in
  `charts/gpulease-hub/templates/access.yaml` enforce who may file, sign and label namespaces.
- `GPUApproval` (namespaced, immutable): one signature. `spec.approver` and a request's `spec.requestedBy` are stamped
  from the login by the cluster. Counting is in `internal/approval/evaluate.go`: filing signs for the own environment,
  one person signs once, any rejection wins. Needs Kubernetes 1.36+.
- `GPULease` (namespaced): a grant for a request, named after it and owned by it; only `expiresAt` may change.
  Only the hub creates leases (`internal/controller/placement.go`, rules in `internal/placement`), one pass at a time,
  oldest request first. A cluster silent for 90s gets nothing new. The agent sets `status.ready`.
- **Lifetime** (`internal/controller/lifetime.go`): the hub moves a lease to `Expiring`, then `Expired`. A protected
  environment's lease is never expired; it stays `Expiring`, marked overdue. A request with `spec.extends` is an
  extension: same approvals, applied once, refused if someone is waiting (phase `Extended` or `Rejected`).
- **Stopping work** (`internal/allowance/reclaim.go`): when usage exceeds the leases, the agent pauses the Job's Kueue
  workload or deletes the pod, newest first, never a pod older than the namespace's `gpulease.dev/managed-since`.
  If the hub is unreachable, nothing is stopped.
- `GPUReclaim` (namespaced, immutable, `internal/controller/reclaim.go`): for a `Queued` request. The hub picks
  targets (`internal/placement/reclaim.go`), holders sign with `GPUApproval.spec.reclaim`, then after
  `emergencyReclaim.notice` the leases become `Reclaimed`. Capacity is reserved for the asking request meanwhile.
  Requests older than `holdAfter` cannot be passed.
- **On a GPU cluster** (`internal/allowance`): for each leased namespace the agent keeps a `ResourceQuota` (the hard
  limit), a `ClusterQueue` and a `LocalQueue` named `default`. It never adopts an existing namespace unless it is
  labelled `gpulease.dev/managed=true`. If the hub is unreachable, limits stay as they are.
- Each agent logs in to the hub as `gpulease-agent-<cluster>` and can write only its own cluster's objects.

GPU capacity comes from Kubernetes node allocatable and pod limits, not from metrics.
MIG slices are resources named `nvidia.com/mig-<profile>` (mixed strategy).

## Layout
| Path | Contents |
|---|---|
| `api/v1alpha1` | API types (run `make generate` after changing them) |
| `cmd/agent`, `cmd/hub` | Agent and hub entry points |
| `internal/controller` | Hub reconcilers |
| `internal/approval` | Who must approve, as pure functions |
| `internal/placement` | Which cluster gets a lease |
| `internal/allowance` | Limits on a GPU cluster |
| `examples/` | Sample resources |
| `internal/discovery` | Turns nodes and pods into GPU pools |
| `charts/` | Helm charts for hub and agent |
| `deploy/argocd` | ApplicationSets for Kueue and the GPU Operator |

## Build and test
    make build
    make test
    make generate

## Install
Two routes: the Helm steps below, or plain manifests in `install/hub/` and `install/agent/` (replace every `REPLACE_`
value, then `kubectl apply -f`). The files there are generated: change the charts, then run `make install-yaml`.
Never commit a filled-in hub kubeconfig.

Needs: Argo CD (with ApplicationSets) on the hub, and GPU nodes that meet NVIDIA GPU Operator requirements.

1. Hub: build the image with `docker build --build-arg CMD=hub`, push it, then
   `helm install gpulease-hub charts/gpulease-hub -n gpulease --create-namespace --set image.repository=<repo> --set image.tag=<tag>`
   (Helm does not upgrade CRDs: on upgrade run `kubectl apply -f charts/gpulease-hub/crds/`.)
   Check: `kubectl get crd gpuclusters.gpulease.dev`
2. Register each GPU cluster in Argo CD with the label `gpulease.dev/role=gpu`.
   Add `gpulease.dev/gpu-operator=external` if it already runs the GPU Operator.
3. Hub: `kubectl apply -f deploy/argocd/`
4. Each GPU cluster: wait until Kueue is ready (`kubectl -n kueue-system rollout status deploy/kueue-controller-manager`), because its
   webhook rejects new Deployments before then. If the agent install still fails with a webhook error, retry it. On the hub, apply
   `install/hub/30-agent-access.yaml` with `REPLACE_WITH_CLUSTER_NAME` replaced. Create the Secret `hub-kubeconfig`
   (key `kubeconfig`) for the service account `gpulease-agent-<name>`, then
   `helm install gpulease-agent charts/gpulease-agent -n gpulease --set clusterName=<name> --set image.repository=<repo> --set image.tag=<tag>`
   No images are published yet; build them from the `Dockerfile` (`CMD=agent` is the default).
   Check: `kubectl get gpuclusters` on the hub shows the cluster with a recent heartbeat.

## Rules for agents
- Never create a `GPUReclaim` or turn on forced reclaim unless a human asks for that specific action.
- Never delete a request or shorten a lease unless a human asks: it stops running work.
- Never create a `GPUApproval` or change the `RoleMapping` unless a human asks for that specific decision.
- Ask a human before changing the `ApprovalPolicy`, especially `emergencyReclaim.force`.
- Never edit a request's status by hand to skip approval.
- Never print or commit kubeconfigs or tokens.
- Ask a human before registering or removing a cluster, or changing how a GPU is sliced.
- Update this file in the same change as the behaviour it describes.
