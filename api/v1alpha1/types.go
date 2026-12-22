// Package v1alpha1 holds the two objects behind every fix: what rootline proposes, and what a person
// decided. They are separate kinds so that Kubernetes itself can say who may create which.
//
// +kubebuilder:object:generate=true
// +groupName=rootline.hxrikumar.github.io
package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// GroupVersion is the API these kinds belong to.
var GroupVersion = schema.GroupVersion{Group: "rootline.hxrikumar.github.io", Version: "v1alpha1"}

// AddToScheme registers the kinds with a client.
func AddToScheme(s *runtime.Scheme) error {
	s.AddKnownTypes(GroupVersion, &Fix{}, &FixList{}, &Approval{}, &ApprovalList{})
	metav1.AddToGroupVersion(s, GroupVersion)
	return nil
}

// Phase says how far a fix has come.
type Phase string

// A fix ends in one of the phases from Fixed down.
const (
	Proposed    Phase = "Proposed" // waiting for a person
	Applying    Phase = "Applying"
	Checking    Phase = "Checking" // applied; waiting to see whether the trouble stops
	RollingBack Phase = "RollingBack"

	Fixed      Phase = "Fixed"
	RolledBack Phase = "RolledBack" // it didn't help, so the cluster is as it was
	Unverified Phase = "Unverified" // applied, but the monitoring couldn't say whether it helped
	Refused    Phase = "Refused"    // the object changed after the proposal, so nothing was done
	Rejected   Phase = "Rejected"
	Expired    Phase = "Expired"
	Failed     Phase = "Failed" // needs a person
)

// Done reports whether nothing more will happen.
func (p Phase) Done() bool {
	switch p {
	case "", Proposed, Applying, Checking, RollingBack:
		return false
	}
	return true
}

// Target names the object to fix.
type Target struct {
	Kind      string `json:"kind"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
}

func (t Target) String() string { return t.Namespace + "/" + t.Kind + "/" + t.Name }

// Change sets one part of the target.
type Change struct {
	// Path of the setting, such as /spec/replicas. List items go by name. Empty means the whole object.
	Path string `json:"path"`
	// From is the value now, as JSON. The fix is refused if this is no longer true. Empty means not set.
	From string `json:"from,omitempty"`
	// To is the value to set, as JSON. Empty means remove it.
	To string `json:"to,omitempty"`
}

// FixSpec can't be edited, so what a person approves is what runs.
type FixSpec struct {
	Incident string `json:"incident"`
	Target   Target `json:"target"`
	// Changes are worked out by code from the recorded history, never written by a model.
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=50
	Changes []Change `json:"changes"`
	// Why is the investigator's explanation. A model wrote it.
	// +kubebuilder:validation:MaxLength=2000
	Why string `json:"why"`
	// Alerts that should stop once this has worked.
	Alerts []string `json:"alerts,omitempty"`
	// Services that should answer requests again as they did before ChangedAt.
	Services []string `json:"services,omitempty"`
	// ChangedAt is when the incident first saw the target change.
	ChangedAt metav1.Time `json:"changedAt"`
}

// FixStatus is written by the operator only.
type FixStatus struct {
	Phase      Phase        `json:"phase,omitempty"`
	Message    string       `json:"message,omitempty"`
	ApprovedBy string       `json:"approvedBy,omitempty"`
	AppliedAt  *metav1.Time `json:"appliedAt,omitempty"`
	QuietSince *metav1.Time `json:"quietSince,omitempty"`
	FinishedAt *metav1.Time `json:"finishedAt,omitempty"`
}

// Fix is a proposed repair.
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:printcolumn:name="Target",type=string,JSONPath=`.spec.target.name`
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`
// +kubebuilder:printcolumn:name="Approved by",type=string,JSONPath=`.status.approvedBy`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
type Fix struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata"`
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="a proposed fix can't be edited"
	Spec   FixSpec   `json:"spec"`
	Status FixStatus `json:"status,omitempty"`
}

// FixList is a list of fixes.
//
// +kubebuilder:object:root=true
type FixList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata"`
	Items           []Fix `json:"items"`
}

// The two decisions.
const (
	Approve = "Approve"
	Reject  = "Reject"
)

// ApprovalSpec records who decided what.
type ApprovalSpec struct {
	// FixUID ties the decision to one exact fix, so a later fix with the same name needs its own.
	FixUID string `json:"fixUID"`
	// +kubebuilder:validation:Enum=Approve;Reject
	Decision string `json:"decision"`
	// By must be the name of the account that creates this. The API server checks it.
	By string `json:"by"`
}

// Approval is a person's decision about the fix with the same name.
//
// +kubebuilder:object:root=true
// +kubebuilder:printcolumn:name="Decision",type=string,JSONPath=`.spec.decision`
// +kubebuilder:printcolumn:name="By",type=string,JSONPath=`.spec.by`
type Approval struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata"`
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="a decision can't be edited"
	Spec ApprovalSpec `json:"spec"`
}

// ApprovalList is a list of approvals.
//
// +kubebuilder:object:root=true
type ApprovalList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata"`
	Items           []Approval `json:"items"`
}
