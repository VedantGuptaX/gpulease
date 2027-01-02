package controller

import (
	"context"
	"slices"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/api/equality"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	"github.com/VedantGuptaX/gpulease/api/v1alpha1"
	"github.com/VedantGuptaX/gpulease/internal/approval"
	"github.com/VedantGuptaX/gpulease/internal/placement"
)

// reclaim moves each GPUReclaim along: pick the leases, collect the holders'
// signatures, give notice. The leases themselves are ended by age. Items are
// updated in place. It returns when the next deadline is due.
func (r *PlacementReconciler) reclaim(ctx context.Context, reclaims []v1alpha1.GPUReclaim, requests []v1alpha1.GPURequest,
	leases []v1alpha1.GPULease, clusters []v1alpha1.GPUCluster, taken []v1alpha1.GPULeaseSpec,
	policy v1alpha1.ApprovalPolicySpec, now time.Time) (time.Duration, error) {

	find := func(namespace, name string) *v1alpha1.GPURequest {
		for i := range requests {
			if requests[i].Namespace == namespace && requests[i].Name == name {
				return &requests[i]
			}
		}
		return nil
	}
	live := map[types.NamespacedName]v1alpha1.GPULease{}
	for _, l := range leases {
		if !ended(l) {
			live[types.NamespacedName{Namespace: l.Namespace, Name: l.Name}] = l
		}
	}
	claimed := map[types.NamespacedName]bool{} // already being reclaimed by someone
	for _, rc := range reclaims {
		if rc.Status.Phase == v1alpha1.ReclaimPending || rc.Status.Phase == v1alpha1.ReclaimNoticed {
			for _, t := range rc.Status.Targets {
				claimed[types.NamespacedName{Namespace: t.Namespace, Name: t.Lease}] = true
			}
		}
	}
	var next time.Duration
	due := func(at time.Time) {
		if d := at.Sub(now); d > 0 && (next == 0 || d < next) {
			next = d
		}
	}

	for i := range reclaims {
		rc := &reclaims[i]
		before := rc.Status.DeepCopy()
		finish := func(phase v1alpha1.ReclaimPhase, message string) {
			rc.Status.Phase, rc.Status.Message = phase, message
		}
		request := find(rc.Namespace, rc.Spec.Request)
		switch rc.Status.Phase {
		case "", v1alpha1.ReclaimPending, v1alpha1.ReclaimNoticed:
		default:
			continue // finished
		}

		switch {
		case request == nil:
			finish(v1alpha1.ReclaimCancelled, "there is no such request")
		case request.Status.Phase == v1alpha1.RequestActive:
			if rc.Status.Phase == v1alpha1.ReclaimNoticed && !now.Before(rc.Status.ExecuteAt.Time) {
				finish(v1alpha1.ReclaimCompleted, "the request was granted")
			} else {
				finish(v1alpha1.ReclaimCancelled, "capacity became free; nothing is taken")
			}
		case request.Status.Phase == v1alpha1.RequestPending || request.Status.Phase == "":
			finish(v1alpha1.ReclaimPending, "waiting for the request to be approved")
		case request.Status.Phase != v1alpha1.RequestQueued:
			finish(v1alpha1.ReclaimCancelled, "the request is no longer waiting")
		case rc.Status.Phase == v1alpha1.ReclaimNoticed:
			due(rc.Status.ExecuteAt.Time)
		default:
			// A target that ended by itself means picking again.
			if slices.ContainsFunc(rc.Status.Targets, func(t v1alpha1.ReclaimTarget) bool {
				_, ok := live[types.NamespacedName{Namespace: t.Namespace, Name: t.Lease}]
				return !ok
			}) {
				rc.Status.Targets, rc.Status.Approvals = nil, nil
			}
			if len(rc.Status.Targets) == 0 {
				if _, err := placement.Choose(clusters, taken, request.Spec, now); err == nil {
					finish(v1alpha1.ReclaimCancelled, "capacity is free; nothing is taken")
					break
				}
				var held []placement.Held
				for key, l := range live {
					owner := find(key.Namespace, l.Spec.Request)
					if owner == nil || claimed[key] || key.Namespace == rc.Namespace {
						continue
					}
					held = append(held, placement.Held{
						ReclaimTarget: v1alpha1.ReclaimTarget{Namespace: key.Namespace, Lease: key.Name, Environment: owner.Status.Environment, Count: l.Spec.Count},
						Cluster:       l.Spec.Cluster, Resource: l.Spec.Resource, Granted: l.CreationTimestamp.Time,
						Protected: protected(owner.Status.Environment, policy),
					})
				}
				cluster, take := placement.Pick(clusters, taken, held, request.Spec, rc.Spec.Force, now)
				if len(take) == 0 {
					finish(v1alpha1.ReclaimRejected, "no leases can be taken that would make room")
					break
				}
				var holders []approval.Holder
				rc.Status.Cluster = cluster
				for _, h := range take {
					rc.Status.Targets = append(rc.Status.Targets, h.ReclaimTarget)
					holders = append(holders, approval.Holder{Environment: h.Environment})
					claimed[types.NamespacedName{Namespace: h.Namespace, Name: h.Lease}] = true
				}
				names, err := approval.Reclaim(holders, policy.EmergencyReclaim, rc.Spec.Force)
				if err != nil {
					rc.Status.Targets = nil
					finish(v1alpha1.ReclaimRejected, err.Error())
					break
				}
				rc.Status.Approvers = strings.Join(names, ",")
				if !rc.Spec.Force {
					for _, n := range names {
						rc.Status.Approvals = append(rc.Status.Approvals, v1alpha1.RequiredApproval{Environment: n, Rules: []string{"holder"}})
					}
				}
				deadline := metav1.NewTime(now.Add(policy.ApprovalTimeout.Duration))
				rc.Status.ApproveBy = &deadline
			}
			agreed := rc.Spec.Force
			if !agreed {
				result, err := r.holderDecisions(ctx, rc, request.Status.Environment)
				if err != nil {
					return 0, err
				}
				rc.Status.Approvals = result.Approvals
				switch {
				case result.Phase == v1alpha1.RequestRejected:
					finish(v1alpha1.ReclaimRefused, result.Message)
				case result.Phase == v1alpha1.RequestQueued:
					agreed = true
				case !now.Before(rc.Status.ApproveBy.Time):
					finish(v1alpha1.ReclaimExpired, "not answered in time")
				default:
					finish(v1alpha1.ReclaimPending, result.Message)
					due(rc.Status.ApproveBy.Time)
				}
			}
			if agreed {
				at := metav1.NewTime(now.Add(policy.EmergencyReclaim.Notice.Duration))
				rc.Status.ExecuteAt = &at
				finish(v1alpha1.ReclaimNoticed, "the leases end at "+at.UTC().Format(time.RFC3339))
				due(at.Time)
				next = min(next, max(policy.EmergencyReclaim.Notice.Duration, time.Second))
			}
		}
		if !equality.Semantic.DeepEqual(before, &rc.Status) {
			if err := r.Status().Update(ctx, rc); client.IgnoreNotFound(err) != nil {
				return 0, err
			}
		}
	}
	return next, nil
}

// holderDecisions counts the signatures filed for a reclaim.
func (r *PlacementReconciler) holderDecisions(ctx context.Context, rc *v1alpha1.GPUReclaim, ownEnvironment string) (approval.Result, error) {
	var all v1alpha1.GPUApprovalList
	if err := r.List(ctx, &all, client.InNamespace(rc.Namespace)); err != nil {
		return approval.Result{}, err
	}
	slices.SortFunc(all.Items, func(a, b v1alpha1.GPUApproval) int {
		if c := a.CreationTimestamp.Compare(b.CreationTimestamp.Time); c != 0 {
			return c
		}
		return strings.Compare(a.Name, b.Name)
	})
	var decisions []v1alpha1.GPUApprovalSpec
	for i := range all.Items {
		a := &all.Items[i]
		if a.Spec.Reclaim != rc.Name || a.CreationTimestamp.Before(&rc.CreationTimestamp) {
			continue
		}
		if len(a.OwnerReferences) == 0 { // ties the signature to this reclaim only
			if err := controllerutil.SetOwnerReference(rc, a, r.Scheme()); err != nil {
				return approval.Result{}, err
			}
			if err := r.Update(ctx, a); err != nil {
				return approval.Result{}, err
			}
		} else if a.OwnerReferences[0].UID != rc.UID {
			continue
		}
		decisions = append(decisions, a.Spec)
	}
	return approval.Evaluate(rc.Status.Approvals, ownEnvironment, rc.Spec.RequestedBy, decisions), nil
}
