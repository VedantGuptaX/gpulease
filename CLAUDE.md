@AGENTS.md

# Development handoff

The source of truth for where the project is and what comes next. `AGENTS.md` (imported above) describes the
architecture, layout, build and install. Update both in the same change as the code.

## How the owner wants to work
- **Plan first.** For each module give a short plan and wait for approval before changing anything.
- **Plain language, short answers.** Say directly what is done, what is not, and what is unverified.
- **Ask before pushing.** The repository is public.
- **YAML first.** Every action is a Kubernetes resource applied with YAML. A hosted console (front end, back end,
  database) will later fill in the same YAML templates and apply them. Do not build the console until asked.
- **Self-install.** Anyone with any number of GPU clusters must be able to install and run it with little manual work.
  No fixed cluster names or GPU counts in code.
- **Documentation** describes real hardware (the target is 5 NVIDIA H200s). State no result that has not been measured
  on it, and do not describe test environments.
- Never print or commit kubeconfigs or tokens.

## Where things stand
| Module | Scope | State |
|---|---|---|
| 1. Foundation | `GPUCluster`, agent with GPU discovery, Helm charts, Argo CD apps | Done |
| 2a. Requests | `GPURequest`, `GPULease` type, hub controller | Done |
| 2b. Approval rules | `ApprovalPolicy`, who must approve, expiry of unanswered requests | Done |
| 2c. Roles and signing | `RoleMapping`, `GPUApproval`, admission policies, `Queued` / `Rejected` | Done |
| **2d. Placement** | Put a `Queued` request on a cluster and give it GPUs | **Next** |
| 2e. Expiry and reclaim | Capacity returns to the pool | Not started |
| 3. Monitoring | Prometheus, Grafana, DCGM exporter, alerts | Not started |
| 4. CLI and login | `gpulease` command, Dex/OIDC | Not started |
| 5. Operations | Idle stop, failures, load test | Not started |
| 6. Release and models | Published images, CI, signed images, docs, vLLM | Not started |

2c is commit `4f28f16`.

## Workflow of a request
Built today:

    Env admin applies GPURequest (hub)
      -> admission: must be an admin of the namespace's environment; login name is stamped on it
      -> hub reads the environment from the namespace label
      -> hub reads ApprovalPolicy and works out who must approve        status Pending
    Other env admin applies GPUApproval, if one is needed
      -> admission: must be an admin of that environment; name is stamped
      -> filing counts for the own environment; one person signs once
      -> all signed: Queued | any rejection: Rejected | too late: Expired

Designed but not built (2d and 2e):

    Queued -> hub picks a cluster with free capacity -> hub creates GPULease        status Active
      -> that cluster's agent sees the lease -> sets up Kueue -> workload runs on the GPU or slice
      -> expiry, release or reclaim -> capacity returns                  Released / Expired / Reclaimed

## Tools and their jobs
| Tool | Job | State |
|---|---|---|
| CRDs, controller-runtime (Go) | All GPULease resources and hub logic | In use |
| Admission policies, RBAC | Who may file, sign and label | In use |
| Helm | Installs hub and agent | In use |
| Argo CD ApplicationSets | Installs Kueue and the GPU Operator on each GPU cluster | In use |
| NVIDIA GPU Operator | Drivers, device plugin, MIG (mixed strategy) | Configured in `deploy/argocd` |
| Kueue | Queueing and quota on each GPU cluster | Installed, **not yet used by GPULease** |
| Prometheus, Grafana, DCGM | Monitoring | Phase 3 |
| Dex | Login | Phase 4 |

## Agreed rules
Implemented:
- Nothing is reserved. Every grant is dynamic and requested by an environment admin. Data scientists only view.
- A dev request that amounts to a whole GPU (85% of one card's memory by default, counting the namespace's open slice
  requests) also needs prod approval.
- The super admin cannot file or sign for others. One person cannot give two approvals.
- Approval rules are editable policy, not code.

Agreed, waiting for leases (2d/2e):
- Capacity held by another environment also needs that environment's approval.
- Borrowed capacity is returned when its owner needs it, with notice (15 minutes by default).
- The super admin may force a reclaim only if the toggle is on (off by default). A prod admin asks the super admin.
- Protected environments (`prod`) can refuse. A running prod workload is never taken.
- Only the super admin changes how a GPU is sliced, and only when it is empty.
- Dev work gets a 4 hour limit and stops after 30 idle minutes.

## Next: 2d (placement)
Not planned in detail or approved. Start by giving the owner a plan that answers these:
1. **What runs?** `GPURequest` has no image or pod spec. Either the lease gives the namespace a Kueue quota and users
   submit their own jobs, or the request carries a workload template. The owner must choose.
2. **Which cluster?** Honour `spec.cluster`; otherwise choose one with enough free capacity. Treat a stale heartbeat as
   unavailable. Define "stale".
3. **No double booking.** Only the hub grants. Subtract active leases that the agent's usage report does not show yet.
4. **How the agent learns of leases.** It connects out, so it has to read them from the hub. Its role
   (`install/hub/30-agent-access.yaml`) covers only `gpuclusters`.
5. **Per-cluster identity.** Today any agent identity can update any cluster's status. Fix this before agents act on leases.
6. **Who can see and delete.** Env admins can delete requests; deleting an active one must release its lease.

Done when an approved request runs on a GPU or slice in the chosen cluster, a request with no free capacity stays
`Queued`, and all earlier checks still pass.

## After 2d
- **2e:** expire leases, release, extension requests, reclaim. The decision logic exists (`approval.Reclaim`, unit tested);
  nothing calls it. Add the "held by another environment" approval.
- **3:** central metrics and dashboards: allocation, memory, utilisation, errors, queue and approval wait, idle leases.
  Alerts for failed GPU, unreachable cluster, stuck request. Utilisation for MIG slices needs DCGM profiling metrics.
  Telling approvers about pending requests is suggested after this, not yet agreed.
- **4:** `gpulease free | request | approve | leases | release | usage`, and login through Dex.
- **5:** idle stop, drain failed GPUs, load test with 200 concurrent users.
- **6:** published images, CI, signed images, install docs, then vLLM serving.
- **Later, only when asked:** the hosted console.

## Known gaps
- Never run: a fresh install from `install/` alone, and the GPU Operator path through `deploy/argocd` on real GPU nodes.
- No images are published.
- GPUs used by init or sidecar containers are not counted; cordoned or unhealthy nodes may show as free.
- `kubectl get gpuclusters` columns show the first pool only.
- The `gpulease.dev` domain has not been registered by the owner.

## Checking your work
    make test           # unit tests
    make generate       # after changing api/
    make install-yaml   # after changing charts/

Cluster acceptance checks live in `lab/`, which is git-ignored and exists only on the owner's machine
(`make up`, `make verify`, `make down`). Extend them with each module. In a fresh clone, ask the owner before
assuming anything was checked on a cluster.

## Traps already hit
- The Kubernetes libraries are pinned to 0.37.0 to match controller-runtime 0.25.3.
- The hub needs Kubernetes 1.36+. Offline `helm template` needs `--kube-version` (see the `Makefile`).
- Helm does not upgrade CRDs: apply `charts/gpulease-hub/crds/` on upgrade.
- Re-applying `install/hub/` overwrites an edited `ApprovalPolicy` and `RoleMapping`; Helm keeps them.
- Without a `RoleMapping` named `default`, admission refuses requests and approvals.
- Kueue's webhook refuses new Deployments until it is ready; retry. The Argo CD app keeps `releaseName: kueue`.
- In test YAML, quote names such as `yes` and `no`.
