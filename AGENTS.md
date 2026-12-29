# GPULease

Lets teams request, approve and run GPU work across several Kubernetes clusters from one place.

## Status
Early development. What exists today: clusters report their GPU capacity to the hub.
Not built yet: roles, requests, approvals, leases, placement, monitoring, the `gpulease` CLI.
Do not describe or call anything from the second list as if it existed.

## Architecture
- **Hub cluster:** holds one `GPUCluster` object per GPU cluster. Argo CD on the hub installs components on GPU clusters.
- **GPU cluster:** NVIDIA GPU Operator, Kueue and the `gpulease-agent`. The agent connects out to the hub; the hub does not call the agent.
- `GPUCluster` (`gpulease.dev/v1alpha1`, cluster-scoped): `status.pools[]` with resource, model, memory, total, used, free, plus `status.lastHeartbeat` every 30s.

GPU capacity comes from Kubernetes node allocatable and pod limits, not from metrics.
MIG slices are resources named `nvidia.com/mig-<profile>` (mixed strategy).

## Layout
| Path | Contents |
|---|---|
| `api/v1alpha1` | API types (run `make generate` after changing them) |
| `cmd/agent` | Agent entry point |
| `internal/discovery` | Turns nodes and pods into GPU pools |
| `charts/` | Helm charts for hub and agent |
| `deploy/argocd` | ApplicationSets for Kueue and the GPU Operator |

## Build and test
    make build
    make test
    make generate

## Install
Needs: Argo CD (with ApplicationSets) on the hub, and GPU nodes that meet NVIDIA GPU Operator requirements.

1. Hub: `helm install gpulease-hub charts/gpulease-hub`
   Check: `kubectl get crd gpuclusters.gpulease.dev`
2. Register each GPU cluster in Argo CD with the label `gpulease.dev/role=gpu`.
   Add `gpulease.dev/gpu-operator=external` if it already runs the GPU Operator.
3. Hub: `kubectl apply -f deploy/argocd/`
4. Each GPU cluster: wait until Kueue is ready (`kubectl -n kueue-system rollout status deploy/kueue-controller-manager`), because its
   webhook rejects new Deployments before then. If the agent install still fails with a webhook error, retry it. Create the Secret `hub-kubeconfig` (key `kubeconfig`) for a hub identity that can
   get, list and create `gpuclusters` and update `gpuclusters/status`, then
   `helm install gpulease-agent charts/gpulease-agent -n gpulease --set clusterName=<name> --set image.repository=<repo> --set image.tag=<tag>`
   No agent image is published yet; build it from the `Dockerfile`.
   Check: `kubectl get gpuclusters` on the hub shows the cluster with a recent heartbeat.

## Rules for agents
- Never print or commit kubeconfigs or tokens.
- Ask a human before registering or removing a cluster, or changing how a GPU is sliced.
- Update this file in the same change as the behaviour it describes.
