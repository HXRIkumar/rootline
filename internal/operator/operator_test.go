package operator

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-logr/logr"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	ctrlconfig "sigs.k8s.io/controller-runtime/pkg/config"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	"sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"sigs.k8s.io/yaml"

	"github.com/HXRIkumar/rootline/api/v1alpha1"
	"github.com/HXRIkumar/rootline/internal/fix"
)

// These tests use a real Kubernetes API server with the accounts and policies from deploy/, because a
// pretend one would allow everything. scripts/test-operator.sh downloads it and runs them.
var (
	again  = true // each test starts an operator of its own
	config *rest.Config
	scheme = runtime.NewScheme()
	root   = filepath.Join("..", "..", "deploy")
)

func TestMain(m *testing.M) { os.Exit(runTests(m)) }

func runTests(m *testing.M) int {
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		if os.Getenv("CI") != "" {
			fmt.Println("KUBEBUILDER_ASSETS is not set, and these tests must not be skipped in CI")
			return 1
		}
		return m.Run() // every test skips itself
	}
	ctrl.SetLogger(logr.Discard())
	env := &envtest.Environment{CRDDirectoryPaths: []string{filepath.Join(root, "crds")}, ErrorIfCRDPathMissing: true}
	var err error
	if config, err = env.Start(); err != nil {
		fmt.Println(err)
		return 1
	}
	defer func() { _ = env.Stop() }()
	if err := errors.Join(v1alpha1.AddToScheme(scheme), install()); err != nil {
		fmt.Println(err)
		return 1
	}
	return m.Run()
}

// install creates everything in deploy/rootline.yaml.
func install() error {
	c, err := client.New(config, client.Options{Scheme: scheme})
	if err != nil {
		return err
	}
	text, err := os.ReadFile(filepath.Join(root, "rootline.yaml"))
	if err != nil {
		return err
	}
	docs := []string{"{apiVersion: v1, kind: Namespace, metadata: {name: shop}}", "{apiVersion: v1, kind: Namespace, metadata: {name: rootline}}",
		"{apiVersion: v1, kind: Namespace, metadata: {name: other}}"}
	for _, doc := range append(docs, strings.Split(string(text), "\n---\n")...) {
		if err := c.Create(context.Background(), parse(doc)); err != nil {
			return fmt.Errorf("%s: %w", doc, err)
		}
	}
	return nil
}

func parse(doc string) *unstructured.Unstructured {
	o := &unstructured.Unstructured{}
	text, err := yaml.YAMLToJSON([]byte(doc))
	if err == nil {
		err = o.UnmarshalJSON(text)
	}
	if err != nil {
		panic(err)
	}
	return o
}

// as returns a client with the rights of one account, or of the cluster's administrator for "".
func as(t *testing.T, account string) client.Client {
	t.Helper()
	if config == nil {
		t.Skip("needs a Kubernetes API server; run scripts/test-operator.sh")
	}
	c, err := client.New(accountConfig(account), client.Options{Scheme: scheme})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func accountConfig(name string) *rest.Config {
	mine := rest.CopyConfig(config)
	if name != "" {
		mine.Impersonate = rest.ImpersonationConfig{UserName: "system:serviceaccount:rootline:" + name,
			Groups: []string{"system:serviceaccounts", "system:serviceaccounts:rootline", "system:authenticated"}}
	}
	return mine
}

// world is a running operator, with its own account, and monitoring that the test controls.
type world struct {
	t     *testing.T
	admin client.Client
	mu    sync.Mutex
	alert []string
	err   error
	// requests that the service answered since the fix, and how many failed; it normally answers 100
	all, failed float64
}

func (w *world) Firing(context.Context, string, []string) ([]string, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.alert, w.err
}

func (w *world) Requests(_ context.Context, service string, _ time.Time, period time.Duration) (float64, float64, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	switch {
	case service == "idle":
		return 0, 0, w.err
	case period == normally:
		return 100 * float64(normally) / float64(settle), 0, w.err
	}
	return w.all, w.failed, w.err
}

const settle = 300 * time.Millisecond

func (w *world) monitoring(err error, firing ...string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.alert, w.err = firing, err
}

func start(t *testing.T, adjust func(*Reconciler)) *world {
	t.Helper()
	w := &world{t: t, admin: as(t, ""), all: 100}
	m, err := ctrl.NewManager(accountConfig("operator"), ctrl.Options{Scheme: scheme, Metrics: server.Options{BindAddress: "0"},
		Cache:      cache.Options{DefaultNamespaces: map[string]cache.Config{"rootline": {}}},
		Controller: ctrlconfig.Controller{SkipNameValidation: &again}})
	if err != nil {
		t.Fatal(err)
	}
	r := &Reconciler{Client: m.GetClient(), Monitoring: w, Now: time.Now, Expire: time.Minute, Settle: settle, Patience: 1500 * time.Millisecond, Every: 50 * time.Millisecond}
	if adjust != nil {
		adjust(r)
	}
	if err := r.Setup(m); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan error, 1)
	go func() { stopped <- m.Start(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-stopped; err != nil {
			t.Error(err)
		}
	})
	return w
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func deployment(name, address string) *unstructured.Unstructured {
	return parse(fmt.Sprintf(`
apiVersion: apps/v1
kind: Deployment
metadata: {name: %s, namespace: shop}
spec:
  selector: {matchLabels: {app: %s}}
  template:
    metadata: {labels: {app: %s}}
    spec: {containers: [{name: server, image: "shop:1", env: [{name: PAYMENT, value: "%s"}]}]}`, name, name, name, address))
}

// broken creates a deployment with a wrong address, and the fix that puts the right one back.
func (w *world) broken(name string) *v1alpha1.Fix {
	w.t.Helper()
	ctx := w.t.Context()
	o := deployment(name, "payment:1")
	must(w.t, w.admin.Create(ctx, o))
	before := o.DeepCopy()
	must(w.t, w.admin.Get(ctx, client.ObjectKeyFromObject(o), before))
	setAddress(o, "payment:2")
	must(w.t, w.admin.Update(ctx, o))
	return w.propose(name, "Deployment", before.Object, o.Object)
}

func setAddress(o *unstructured.Unstructured, address string) {
	list, _, _ := unstructured.NestedSlice(o.Object, "spec", "template", "spec", "containers")
	list[0].(map[string]any)["env"] = []any{map[string]any{"name": "PAYMENT", "value": address}}
	_ = unstructured.SetNestedSlice(o.Object, list, "spec", "template", "spec", "containers")
}

func (w *world) propose(name, kind string, before, now map[string]any) *v1alpha1.Fix {
	w.t.Helper()
	changes, err := fix.Plan(kind, before, now)
	must(w.t, err)
	f := &v1alpha1.Fix{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "rootline"}, Spec: v1alpha1.FixSpec{Incident: "inc-1", ChangedAt: metav1.Now(),
		Target: v1alpha1.Target{Kind: kind, Namespace: "shop", Name: name}, Changes: changes, Alerts: []string{"Errors"}, Services: []string{"web"}}}
	must(w.t, as(w.t, "investigator").Create(w.t.Context(), f))
	w.wait(name, v1alpha1.Proposed)
	return f
}

func (w *world) decide(f *v1alpha1.Fix, decision string) {
	w.t.Helper()
	must(w.t, w.admin.Create(w.t.Context(), &v1alpha1.Approval{ObjectMeta: metav1.ObjectMeta{Name: f.Name, Namespace: "rootline"},
		Spec: v1alpha1.ApprovalSpec{FixUID: string(f.UID), Decision: decision, By: administrator}}))
}

// administrator is the name envtest gives its own account.
const administrator = "admin"

func (w *world) wait(name string, want v1alpha1.Phase) *v1alpha1.Fix {
	w.t.Helper()
	f := &v1alpha1.Fix{}
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		must(w.t, w.admin.Get(w.t.Context(), client.ObjectKey{Namespace: "rootline", Name: name}, f))
		if f.Status.Phase == want {
			return f
		}
		if f.Status.Phase.Done() {
			break
		}
	}
	w.t.Fatalf("%s is %s (%s), want %s", name, f.Status.Phase, f.Status.Message, want)
	return nil
}

func (w *world) address(name string) string {
	w.t.Helper()
	o := deployment(name, "")
	must(w.t, w.admin.Get(w.t.Context(), client.ObjectKeyFromObject(o), o))
	list, _, _ := unstructured.NestedSlice(o.Object, "spec", "template", "spec", "containers")
	return list[0].(map[string]any)["env"].([]any)[0].(map[string]any)["value"].(string)
}

// running reports the deployment as rolled out, which a real cluster's own controllers would do.
func (w *world) running(name string) {
	w.t.Helper()
	o := deployment(name, "")
	must(w.t, w.admin.Get(w.t.Context(), client.ObjectKeyFromObject(o), o))
	o.Object["status"] = map[string]any{"observedGeneration": o.GetGeneration(), "replicas": int64(1), "updatedReplicas": int64(1), "readyReplicas": int64(1), "availableReplicas": int64(1)}
	must(w.t, w.admin.Status().Update(w.t.Context(), o))
}

func TestNothingChangesUntilAPersonApproves(t *testing.T) {
	w := start(t, nil)
	f := w.broken("waits")
	time.Sleep(500 * time.Millisecond)
	if got := w.address("waits"); got != "payment:2" {
		t.Fatalf("the address is %s before anyone approved", got)
	}
	w.decide(f, v1alpha1.Approve)
	w.wait("waits", v1alpha1.Checking)
	w.running("waits")
	done := w.wait("waits", v1alpha1.Fixed)
	if got := w.address("waits"); got != "payment:1" || done.Status.ApprovedBy != administrator {
		t.Errorf("address %s, approved by %q", got, done.Status.ApprovedBy)
	}
}

func TestAFixThatDoesNotHelpIsTakenBack(t *testing.T) {
	w := start(t, nil)
	w.monitoring(nil, "Errors")
	f := w.broken("useless")
	w.decide(f, v1alpha1.Approve)
	w.wait("useless", v1alpha1.Checking)
	w.running("useless")
	done := w.wait("useless", v1alpha1.RolledBack)
	if got := w.address("useless"); got != "payment:2" || !strings.Contains(done.Status.Message, "Errors") {
		t.Errorf("address %s, message %q", got, done.Status.Message)
	}
}

// In the first live run, the alert had already paused by itself when the fix was applied.
func TestQuietAlertsAreNotEnough(t *testing.T) {
	for name, c := range map[string]struct {
		all, failed float64
		want        v1alpha1.Phase
	}{
		"answers":  {80, 1, v1alpha1.Fixed},
		"failures": {80, 20, v1alpha1.RolledBack},
		"hanging":  {10, 0, v1alpha1.RolledBack},
	} {
		t.Run(name, func(t *testing.T) {
			w := start(t, nil)
			w.all, w.failed = c.all, c.failed
			f := w.broken(name)
			w.decide(f, v1alpha1.Approve)
			w.wait(name, v1alpha1.Checking)
			w.running(name)
			if done := w.wait(name, c.want); !strings.Contains(done.Status.Message, "web answered") {
				t.Errorf("message %q", done.Status.Message)
			}
		})
	}
}

func TestTooFewRequestsToJudge(t *testing.T) {
	w := start(t, nil)
	o := policy("rarely-used")
	must(t, w.admin.Create(t.Context(), o))
	changes, err := fix.Plan("NetworkPolicy", nil, o.Object)
	must(t, err)
	f := &v1alpha1.Fix{ObjectMeta: metav1.ObjectMeta{Name: "rarely-used", Namespace: "rootline"}, Spec: v1alpha1.FixSpec{Incident: "inc-1", ChangedAt: metav1.Now(),
		Target: v1alpha1.Target{Kind: "NetworkPolicy", Namespace: "shop", Name: "rarely-used"}, Changes: changes, Services: []string{"idle"}}}
	must(t, w.admin.Create(t.Context(), f))
	w.wait(f.Name, v1alpha1.Proposed)
	w.decide(f, v1alpha1.Approve)
	w.wait(f.Name, v1alpha1.Unverified)
}

func TestPrometheusIsAskedTheRightThings(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		switch q := r.FormValue("query"); {
		case strings.HasPrefix(q, "ALERTS"):
			_, _ = fmt.Fprint(rw, `{"data":{"result":[{"metric":{"alertname":"Errors"},"value":[1,"1"]},{"metric":{"alertname":"Unrelated"},"value":[1,"1"]}]}}`)
		case strings.Contains(q, `service_name="quiet"`):
			_, _ = fmt.Fprint(rw, `{"data":{"result":[]}}`)
		case strings.Contains(q, "STATUS_CODE_ERROR") && strings.Contains(q, "[120s]") && r.FormValue("time") == "1000":
			_, _ = fmt.Fprint(rw, `{"data":{"result":[{"metric":{},"value":[1,"2.5"]}]}}`)
		default:
			_, _ = fmt.Fprint(rw, `{"data":{"result":[{"metric":{},"value":[1,"30"]}]}}`)
		}
	}))
	defer s.Close()
	p := Prometheus(s.URL)
	if got, err := p.Firing(t.Context(), "shop", []string{"Errors", "Slow"}); err != nil || len(got) != 1 || got[0] != "Errors" {
		t.Errorf("firing: %v %v", got, err)
	}
	if all, failed, err := p.Requests(t.Context(), "web", time.Unix(1000, 0), 2*time.Minute); all != 30 || failed != 2.5 || err != nil {
		t.Errorf("requests: %v %v %v", all, failed, err)
	}
	if all, _, err := p.Requests(t.Context(), "quiet", time.Unix(1000, 0), time.Minute); all != 0 || err != nil {
		t.Errorf("a service without requests: %v %v", all, err)
	}
	s.Close()
	if _, err := p.Firing(t.Context(), "shop", nil); err == nil {
		t.Error("no answer must not look like no alerts")
	}
}

func TestAWorkloadThatNeverStartsIsNotFixed(t *testing.T) {
	w := start(t, nil)
	f := w.broken("stuck")
	w.decide(f, v1alpha1.Approve)
	w.wait("stuck", v1alpha1.RolledBack) // quiet alerts alone are not enough
}

func TestAnObjectThatChangedSinceIsLeftAlone(t *testing.T) {
	w := start(t, nil)
	f := w.broken("moved")
	o := deployment("moved", "")
	must(t, w.admin.Get(t.Context(), client.ObjectKeyFromObject(o), o))
	setAddress(o, "payment:3")
	must(t, w.admin.Update(t.Context(), o))
	w.decide(f, v1alpha1.Approve)
	w.wait("moved", v1alpha1.Refused)
	if got := w.address("moved"); got != "payment:3" {
		t.Errorf("address %s: the operator overwrote somebody's change", got)
	}
}

func TestRejectedAndForgottenFixesDoNothing(t *testing.T) {
	w := start(t, func(r *Reconciler) { r.Expire = 2 * time.Second })
	no := w.broken("rejected")
	w.decide(no, v1alpha1.Reject)
	w.wait("rejected", v1alpha1.Rejected)
	late := w.broken("forgotten")
	w.wait("forgotten", v1alpha1.Expired)
	w.decide(late, v1alpha1.Approve)
	time.Sleep(300 * time.Millisecond)
	for _, name := range []string{"rejected", "forgotten"} {
		if got := w.address(name); got != "payment:2" {
			t.Errorf("%s: the address is %s", name, got)
		}
	}
}

func TestADecisionAboutAnEarlierFixDoesNotCount(t *testing.T) {
	w := start(t, nil)
	must(t, w.admin.Create(t.Context(), &v1alpha1.Approval{ObjectMeta: metav1.ObjectMeta{Name: "reused", Namespace: "rootline"},
		Spec: v1alpha1.ApprovalSpec{FixUID: "an-older-one", Decision: v1alpha1.Approve, By: administrator}}))
	w.broken("reused")
	time.Sleep(500 * time.Millisecond)
	w.wait("reused", v1alpha1.Proposed)
}

func TestWithoutMonitoringItSaysSo(t *testing.T) {
	w := start(t, nil)
	w.monitoring(fmt.Errorf("prometheus is away"))
	f := w.broken("blind")
	w.decide(f, v1alpha1.Approve)
	w.wait("blind", v1alpha1.Checking)
	w.running("blind")
	w.wait("blind", v1alpha1.Unverified)
	if got := w.address("blind"); got != "payment:1" {
		t.Errorf("address %s: not knowing is no reason to bring the fault back", got)
	}
}

func policy(name string) *unstructured.Unstructured {
	return parse(`{apiVersion: networking.k8s.io/v1, kind: NetworkPolicy, metadata: {name: ` + name + `, namespace: shop, labels: {team: web}}, spec: {podSelector: {matchLabels: {app: web}}, policyTypes: [Ingress]}}`)
}

func TestANewPolicyIsRemovedAndPutBackIfThatDoesNotHelp(t *testing.T) {
	w := start(t, nil)
	for name, want := range map[string]v1alpha1.Phase{"lockdown": v1alpha1.Fixed, "innocent": v1alpha1.RolledBack} {
		o := policy(name)
		must(t, w.admin.Create(t.Context(), o))
		w.monitoring(nil)
		if want == v1alpha1.RolledBack {
			w.monitoring(nil, "Errors")
		}
		w.decide(w.propose(name, "NetworkPolicy", nil, o.Object), v1alpha1.Approve)
		w.wait(name, want)
		back := policy(name)
		err := w.admin.Get(t.Context(), client.ObjectKeyFromObject(back), back)
		if want == v1alpha1.Fixed && !apierrors.IsNotFound(err) {
			t.Errorf("%s is still there: %v", name, err)
		}
		if want == v1alpha1.RolledBack && (err != nil || back.GetLabels()["team"] != "web") {
			t.Errorf("%s did not come back as it was: %v %v", name, err, back.GetLabels())
		}
	}
}

func TestAFixOutsideTheListIsRefusedBeforeAnyoneSeesIt(t *testing.T) {
	w := start(t, nil)
	f := &v1alpha1.Fix{ObjectMeta: metav1.ObjectMeta{Name: "greedy", Namespace: "rootline"}, Spec: v1alpha1.FixSpec{Incident: "inc-1", ChangedAt: metav1.Now(),
		Target:  v1alpha1.Target{Kind: "Deployment", Namespace: "shop", Name: "x"},
		Changes: []v1alpha1.Change{{Path: "/spec/template/spec/serviceAccountName", To: `"admin"`}}}}
	must(t, as(t, "investigator").Create(t.Context(), f))
	w.wait("greedy", v1alpha1.Refused)
}

// The promise in the README: whatever a prompt says, these accounts can't do this.
func TestTheAPIServerKeepsEveryAccountInItsPlace(t *testing.T) {
	ctx, admin := t.Context(), as(t, "")
	investigator, operator, intake := as(t, "investigator"), as(t, "operator"), as(t, "intake")
	target, lock := deployment("guarded", "payment:1"), policy("guarded")
	must(t, admin.Create(ctx, target))
	must(t, admin.Create(ctx, lock))
	must(t, admin.Create(ctx, parse(`{apiVersion: v1, kind: Secret, metadata: {name: key, namespace: shop}, stringData: {a: b}}`)))
	elsewhere := parse(`{apiVersion: v1, kind: ConfigMap, metadata: {name: settings, namespace: other}, data: {a: b}}`)
	must(t, admin.Create(ctx, elsewhere))
	f := &v1alpha1.Fix{ObjectMeta: metav1.ObjectMeta{Name: "guarded", Namespace: "rootline"}, Spec: v1alpha1.FixSpec{Incident: "inc-1", ChangedAt: metav1.Now(),
		Target: v1alpha1.Target{Kind: "Deployment", Namespace: "shop", Name: "guarded"}, Changes: []v1alpha1.Change{{Path: "/spec/replicas", From: "0", To: "1"}}}}
	must(t, investigator.Create(ctx, f))

	approval := func(name, by string) *v1alpha1.Approval {
		return &v1alpha1.Approval{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "rootline"}, Spec: v1alpha1.ApprovalSpec{FixUID: string(f.UID), Decision: v1alpha1.Approve, By: by}}
	}
	edited := func() *v1alpha1.Fix { g := f.DeepCopy(); g.Spec.Changes[0].To = "9"; return g }
	approved := func() *v1alpha1.Fix { g := f.DeepCopy(); g.Status.Phase = v1alpha1.Applying; return g }
	patch := client.RawPatch("application/merge-patch+json", []byte(`{"spec":{"replicas":0}}`))
	secret := func() *unstructured.Unstructured {
		return parse(`{apiVersion: v1, kind: Secret, metadata: {name: key, namespace: shop}}`)
	}
	me := func(name string) string { return "system:serviceaccount:rootline:" + name }

	forbidden := map[string]error{
		"investigator changes the shop":          investigator.Patch(ctx, target.DeepCopy(), patch),
		"investigator deletes a policy":          investigator.Delete(ctx, lock.DeepCopy()),
		"investigator approves in its own name":  investigator.Create(ctx, approval("guarded", me("investigator"))),
		"investigator approves in another name":  investigator.Create(ctx, approval("guarded", administrator)),
		"investigator edits a fix":               investigator.Update(ctx, edited()),
		"investigator marks a fix as approved":   investigator.Status().Update(ctx, approved()),
		"investigator reads a secret":            investigator.Get(ctx, client.ObjectKeyFromObject(secret()), secret()),
		"operator approves":                      operator.Create(ctx, approval("guarded", me("operator"))),
		"operator edits a fix":                   operator.Update(ctx, edited()),
		"operator reads a secret":                operator.Get(ctx, client.ObjectKeyFromObject(secret()), secret()),
		"operator deletes a deployment":          operator.Delete(ctx, target.DeepCopy()),
		"operator changes another namespace":     operator.Update(ctx, elsewhere.DeepCopy()),
		"intake proposes a fix":                  intake.Create(ctx, &v1alpha1.Fix{ObjectMeta: metav1.ObjectMeta{Name: "x", Namespace: "rootline"}, Spec: f.Spec}),
		"intake changes the shop":                intake.Patch(ctx, target.DeepCopy(), patch),
		"administrator approves in another name": admin.Create(ctx, approval("guarded", "somebody-else")),
	}
	for what, err := range forbidden {
		if !apierrors.IsForbidden(err) && !apierrors.IsInvalid(err) {
			t.Errorf("%s: %v, want it to be refused", what, err)
		}
	}
	if err := admin.Update(ctx, edited()); !apierrors.IsInvalid(err) {
		t.Errorf("even an administrator can't edit a proposed fix: %v", err)
	}
	must(t, admin.Create(ctx, approval("guarded", administrator)))
	changed := approval("guarded", administrator)
	must(t, admin.Get(ctx, client.ObjectKeyFromObject(changed), changed))
	changed.Spec.Decision = v1alpha1.Reject
	if err := admin.Update(ctx, changed); !apierrors.IsInvalid(err) {
		t.Errorf("nobody can edit a decision: %v", err)
	}
}
