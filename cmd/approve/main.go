// Command approve shows a proposed fix to a person, asks for a decision, and follows what happens.
//
//	go run ./cmd/approve             lists the fixes that are waiting
//	go run ./cmd/approve <name>      shows one and asks
package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"time"
	"unicode"

	authv1 "k8s.io/api/authentication/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/HXRIkumar/rootline/api/v1alpha1"
	"github.com/HXRIkumar/rootline/internal/fix"
)

const namespace = "rootline"

func main() {
	kubeconfig := flag.String("kubeconfig", "data/kubeconfig", "your own access to the cluster")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, *kubeconfig, flag.Arg(0)); err != nil {
		fmt.Fprintln(os.Stderr, "approve:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, kubeconfig, name string) error {
	config, err := clientcmd.BuildConfigFromFlags("", kubeconfig)
	if err != nil {
		return err
	}
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		return err
	}
	c, err := client.New(config, client.Options{Scheme: scheme})
	if err != nil {
		return err
	}
	if name == "" {
		return list(ctx, c)
	}
	f := &v1alpha1.Fix{}
	key := client.ObjectKey{Namespace: namespace, Name: name}
	if err := c.Get(ctx, key, f); err != nil {
		return err
	}
	show(f)
	if f.Status.Phase != v1alpha1.Proposed {
		return fmt.Errorf("this fix is not waiting for a decision: %s, %s", f.Status.Phase, f.Status.Message)
	}

	// The API server only accepts a decision under the name of the account that sends it.
	clients, err := kubernetes.NewForConfig(config)
	if err != nil {
		return err
	}
	me, err := clients.AuthenticationV1().SelfSubjectReviews().Create(ctx, &authv1.SelfSubjectReview{}, metav1.CreateOptions{})
	if err != nil {
		return err
	}
	by := me.Status.UserInfo.Username
	fmt.Printf("\nYou are %s. Type approve or reject, or press Enter to decide later: ", by)
	answer, _ := bufio.NewReader(os.Stdin).ReadString('\n') // no input is not a yes
	decision, ok := map[string]string{"approve": v1alpha1.Approve, "reject": v1alpha1.Reject}[strings.TrimSpace(answer)]
	if !ok {
		fmt.Println("Nothing decided.")
		return nil
	}
	if err := c.Create(ctx, &v1alpha1.Approval{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name},
		Spec:       v1alpha1.ApprovalSpec{FixUID: string(f.UID), Decision: decision, By: by},
	}); err != nil {
		return err
	}
	return follow(ctx, c, key)
}

func list(ctx context.Context, c client.Client) error {
	fixes := &v1alpha1.FixList{}
	if err := c.List(ctx, fixes, client.InNamespace(namespace)); err != nil {
		return err
	}
	waiting := 0
	for _, f := range fixes.Items {
		if f.Status.Phase == v1alpha1.Proposed {
			waiting++
			fmt.Printf("%s  %s\n", f.Name, clean(f.Spec.Target.String()))
		}
	}
	if waiting == 0 {
		fmt.Println("No fix is waiting for a decision.")
	}
	return nil
}

func show(f *v1alpha1.Fix) {
	fmt.Printf("Fix       %s\nObject    %s\nWhy       %s\n          (written by a model; the changes below are not)\nChanges\n", f.Name, clean(f.Spec.Target.String()), clean(f.Spec.Why))
	for _, line := range fix.Describe(f.Spec.Changes) {
		fmt.Println("  ", clean(line))
	}
}

// clean removes control characters, so that text from a log can't rewrite what is on the screen.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return '·'
		}
		return r
	}, s)
}

func follow(ctx context.Context, c client.Client, key client.ObjectKey) error {
	last := ""
	for {
		f := &v1alpha1.Fix{}
		if err := c.Get(ctx, key, f); err != nil {
			return err
		}
		if now := fmt.Sprintf("%s: %s", f.Status.Phase, clean(f.Status.Message)); now != last {
			fmt.Println(time.Now().Format(time.TimeOnly), now)
			last = now
		}
		if f.Status.Phase.Done() {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}
