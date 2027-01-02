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
| 2d. Placement | `GPULease`, quota and Kueue queue on the GPU cluster | Done |
| 2e part 1. Expiry | Warning, expiry, release, extension, stopping work, maximum durations | Done |
| 2e part 2. Reclaim | `GPUReclaim`, forced reclaim, queue fairness | Done |
| **3. Monitoring** | Prometheus, Grafana, DCGM exporter, alerts | **Next** |
| 4. CLI and login | `gpulease` command, Dex/OIDC | Not started |
| 5. Operations | Idle stop, failures, load test | Not started |
| 6. Release and models | Published images, CI, signed images, docs, vLLM | Not started |

Last finished: 2e. Module 2 is complete. **Start by giving the owner a plan for module 3.**
Upgrading from a build without 2d: create the per-cluster agent login (`install/hub/30-agent-access.yaml`), point
each cluster's `hub-kubeconfig` at it, and apply the CRDs.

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
      -> hub picks a cluster with free capacity and creates GPULease    status Active
      -> that cluster's agent sets ResourceQuota and Kueue queue        lease ready
      -> the team submits jobs there

      -> warning, then expiry or release: work stops, capacity returns   Expiring / Expired

      -> GPUReclaim, holders sign, notice -> capacity returns early     Reclaimed

## Tools and their jobs
| Tool | Job | State |
|---|---|---|
| CRDs, controller-runtime (Go) | All GPULease resources and hub logic | In use |
| Admission policies, RBAC | Who may file, sign and label | In use |
| Helm | Installs hub and agent | In use |
| Argo CD ApplicationSets | Installs Kueue and the GPU Operator on each GPU cluster | In use |
| NVIDIA GPU Operator | Drivers, device plugin, MIG (mixed strategy) | Configured in `deploy/argocd` |
| Kueue | Queueing and quota on each GPU cluster | In use: queues jobs within the quota |
| Prometheus, Grafana, DCGM | Monitoring | Phase 3 |
| Dex | Login | Phase 4 |

## Agreed rules
Implemented:
- Nothing is reserved. Every grant is dynamic and requested by an environment admin. Data scientists only view.
- A dev request that amounts to a whole GPU (85% of one card's memory by default, counting the namespace's open slice
  requests) also needs prod approval.
- The super admin cannot file or sign for others. One person cannot give two approvals.
- Approval rules are editable policy, not code.

Built in 2e (reclaim), and agreed but not built yet (slicing, idle stop):
- Capacity held by another environment also needs that environment's approval.
- Borrowed capacity is returned when its owner needs it, with notice (15 minutes by default).
- The super admin may force a reclaim only if the toggle is on (off by default). A prod admin asks the super admin.
- Protected environments (`prod`) can refuse. A running prod workload is never taken.
- Only the super admin changes how a GPU is sliced, and only when it is empty.
- Dev work gets a 4 hour limit and stops after 30 idle minutes.

## Next: module 3 (monitoring)
Not planned in detail or approved. Scope is under "Later modules".

## Later modules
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
- Only managed namespaces are limited; a lease does not stop other namespaces from using a free GPU.
- For up to about 10s after a lease ends, the old quota is still in place while the hub may grant the GPU again.
- A team with several leases of one size has its newest work stopped first; work is not tied to a particular lease.
- An overdue protected lease holds its GPUs until someone deletes the request.
- Nobody is notified of a reclaim: holders must look (`kubectl get gpureclaims -A`).
- A reclaim takes only leases of the resource asked for; it cannot combine slices into a whole GPU.
- `maxDurations` limits each request or extension, not the total time with extensions.
- Changing how a GPU is sliced is not built.
- The agent may delete any pod on its cluster (its role allows it); it only does so in managed namespaces.
- Any agent can read all leases.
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
- An existing `ApprovalPolicy` gets no `maxDurations` on upgrade; add them by hand.
- Without a `RoleMapping` named `default`, admission refuses requests and approvals.
- Kueue's webhook refuses new Deployments until it is ready; retry. The Argo CD app keeps `releaseName: kueue`.
- In test YAML, quote names such as `yes`, `no` and `off`.
- `kubectl patch --subresource=status` reads first. Agents cannot get a lease's status, only update it, so test agent
  permissions with a plain update (`kubectl replace --raw`).
- On the owner's machine, `kind` clusters crash-loop after a reboot until the inotify limits are raised again
  (`fs.inotify.max_user_instances=512`, `max_user_watches=524288`).
