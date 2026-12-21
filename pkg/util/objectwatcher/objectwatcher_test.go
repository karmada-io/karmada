/*
Copyright 2026 The Karmada Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package objectwatcher

import (
	"context"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/wait"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"

	configv1alpha1 "github.com/karmada-io/karmada/pkg/apis/config/v1alpha1"
	workv1alpha2 "github.com/karmada-io/karmada/pkg/apis/work/v1alpha2"
	"github.com/karmada-io/karmada/pkg/resourceinterpreter"
	"github.com/karmada-io/karmada/pkg/util"
	"github.com/karmada-io/karmada/pkg/util/fedinformer"
	"github.com/karmada-io/karmada/pkg/util/fedinformer/genericmanager"
	"github.com/karmada-io/karmada/pkg/util/fedinformer/keys"
	"github.com/karmada-io/karmada/pkg/util/helper"
)

const testCluster = "member1"

var podGVR = corev1.SchemeGroupVersion.WithResource("pods")

// noHookInterpreter reports that no interpreter hook is enabled, so the watcher
// only applies its built-in retain logic.
type noHookInterpreter struct {
	resourceinterpreter.ResourceInterpreter
}

func (noHookInterpreter) HookEnabled(schema.GroupVersionKind, configv1alpha1.InterpreterOperation) bool {
	return false
}

type watcherHarness struct {
	watcher  *objectWatcherImpl
	member   *dynamicfake.FakeDynamicClient
	informer genericmanager.MultiClusterInformerManager
	mapper   meta.RESTMapper
}

func newWatcherHarness(t *testing.T, existing ...runtime.Object) *watcherHarness {
	t.Helper()
	mapper := meta.NewDefaultRESTMapper([]schema.GroupVersion{corev1.SchemeGroupVersion})
	mapper.Add(corev1.SchemeGroupVersion.WithKind("Pod"), meta.RESTScopeNamespace)

	member := dynamicfake.NewSimpleDynamicClient(scheme.Scheme, existing...)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	informer := genericmanager.NewMultiClusterInformerManager(ctx, fedinformer.StripUnusedFields)
	informer.ForCluster(testCluster, member, 0).Lister(podGVR)
	informer.Start(testCluster)
	informer.WaitForCacheSync(testCluster)
	t.Cleanup(func() { informer.Stop(testCluster) })

	clientFunc := func(string, client.Client, *util.ClientOption) (*util.DynamicClusterClient, error) {
		return &util.DynamicClusterClient{ClusterName: testCluster, DynamicClientSet: member}, nil
	}
	w := NewObjectWatcher(nil, mapper, clientFunc, nil, noHookInterpreter{}, informer).(*objectWatcherImpl)
	return &watcherHarness{watcher: w, member: member, informer: informer, mapper: mapper}
}

func newPod(name string, managed bool) *unstructured.Unstructured {
	pod := &unstructured.Unstructured{}
	pod.SetAPIVersion("v1")
	pod.SetKind("Pod")
	pod.SetNamespace(metav1.NamespaceDefault)
	pod.SetName(name)
	if managed {
		pod.SetLabels(map[string]string{util.ManagedByKarmadaLabel: util.ManagedByKarmadaLabelValue})
	}
	_ = unstructured.SetNestedSlice(pod.Object, []any{map[string]any{"name": "app", "image": "nginx:1.27"}}, "spec", "containers")
	return pod
}

// waitForCache blocks until the member cluster cache reports the pod as present or absent.
func (h *watcherHarness) waitForCache(t *testing.T, name string, present bool) *unstructured.Unstructured {
	t.Helper()
	fedKey, err := keys.FederatedKeyFunc(testCluster, newPod(name, false))
	if err != nil {
		t.Fatal(err)
	}
	var got *unstructured.Unstructured
	err = wait.PollUntilContextTimeout(context.Background(), 10*time.Millisecond, 5*time.Second, true, func(context.Context) (bool, error) {
		obj, err := helper.GetObjectFromCache(h.mapper, h.informer, fedKey)
		if apierrors.IsNotFound(err) {
			return !present, nil
		}
		if err != nil {
			return false, err
		}
		got = obj
		return present, nil
	})
	if err != nil {
		t.Fatalf("cache never reported pod %s present=%v: %v", name, present, err)
	}
	return got
}

func (h *watcherHarness) hasRecord(name string) bool {
	_, ok := h.watcher.GetVersionRecord(testCluster, newPod(name, false))
	return ok
}

func TestObjectWatcher_CreateRecordsVersion(t *testing.T) {
	h := newWatcherHarness(t)

	if err := h.watcher.Create(context.TODO(), testCluster, newPod("web", true)); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	created, err := h.member.Resource(podGVR).Namespace(metav1.NamespaceDefault).Get(context.TODO(), "web", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("pod was not created in the member cluster: %v", err)
	}
	record, ok := h.watcher.GetVersionRecord(testCluster, created)
	if !ok || record != created.GetResourceVersion() {
		t.Errorf("version record = %q (exists=%v), want %q", record, ok, created.GetResourceVersion())
	}
}

func TestObjectWatcher_UpdateSkipsUnchangedObject(t *testing.T) {
	h := newWatcherHarness(t, newPod("web", true))
	clusterObj := h.waitForCache(t, "web", true)

	result, err := h.watcher.Update(context.TODO(), testCluster, newPod("web", true), clusterObj)
	if err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	if result != OperationResultNone {
		t.Errorf("Update() result = %q, want %q", result, OperationResultNone)
	}
	for _, a := range h.member.Actions() {
		if a.GetVerb() == "update" {
			t.Errorf("unexpected update call to the member cluster: %v", a)
		}
	}
	if !h.hasRecord("web") {
		t.Error("version record not set for unchanged object")
	}
}

func TestObjectWatcher_UpdateAppliesChange(t *testing.T) {
	h := newWatcherHarness(t, newPod("web", true))
	clusterObj := h.waitForCache(t, "web", true)

	desired := newPod("web", true)
	_ = unstructured.SetNestedSlice(desired.Object, []any{map[string]any{"name": "app", "image": "nginx:1.28"}}, "spec", "containers")
	if _, err := h.watcher.Update(context.TODO(), testCluster, desired, clusterObj); err != nil {
		t.Fatalf("Update() error = %v", err)
	}

	got, err := h.member.Resource(podGVR).Namespace(metav1.NamespaceDefault).Get(context.TODO(), "web", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	containers, _, _ := unstructured.NestedSlice(got.Object, "spec", "containers")
	if image := containers[0].(map[string]any)["image"]; image != "nginx:1.28" {
		t.Errorf("member pod image = %v, want nginx:1.28", image)
	}
}

func TestObjectWatcher_UpdateRefusesUnmanagedObject(t *testing.T) {
	h := newWatcherHarness(t, newPod("web", false))
	clusterObj := h.waitForCache(t, "web", true)

	if _, err := h.watcher.Update(context.TODO(), testCluster, newPod("web", true), clusterObj); err == nil {
		t.Fatal("Update() of an object not managed by Karmada succeeded, want error")
	}

	desired := newPod("web", true)
	desired.SetAnnotations(map[string]string{workv1alpha2.ResourceConflictResolutionAnnotation: workv1alpha2.ResourceConflictResolutionOverwrite})
	if _, err := h.watcher.Update(context.TODO(), testCluster, desired, clusterObj); err != nil {
		t.Fatalf("Update() with conflict resolution %q error = %v", workv1alpha2.ResourceConflictResolutionOverwrite, err)
	}
}

func TestObjectWatcher_DeleteRemovesObjectAndRecord(t *testing.T) {
	h := newWatcherHarness(t)
	if err := h.watcher.Create(context.TODO(), testCluster, newPod("web", true)); err != nil {
		t.Fatal(err)
	}
	h.waitForCache(t, "web", true)

	if err := h.watcher.Delete(context.TODO(), testCluster, newPod("web", true)); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	if _, err := h.member.Resource(podGVR).Namespace(metav1.NamespaceDefault).Get(context.TODO(), "web", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Errorf("pod still exists in the member cluster: err=%v", err)
	}
	if h.hasRecord("web") {
		t.Error("version record still present after Delete()")
	}
}

// The object was applied by Karmada once (so it has a version record), but has
// since lost the managed-by label. Delete must leave it in place and still drop
// the record.
func TestObjectWatcher_DeleteKeepsUnmanagedObject(t *testing.T) {
	h := newWatcherHarness(t, newPod("web", false))
	clusterObj := h.waitForCache(t, "web", true)
	h.watcher.recordVersion(clusterObj, testCluster)
	if !h.hasRecord("web") {
		t.Fatal("precondition: version record not set")
	}

	if err := h.watcher.Delete(context.TODO(), testCluster, newPod("web", true)); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	if _, err := h.member.Resource(podGVR).Namespace(metav1.NamespaceDefault).Get(context.TODO(), "web", metav1.GetOptions{}); err != nil {
		t.Errorf("unmanaged pod was deleted from the member cluster: %v", err)
	}
	if h.hasRecord("web") {
		t.Error("version record leaked for an object no longer managed by Karmada")
	}
}

// When the member object is already gone (e.g. a Job removed by its TTL, or
// deleted by hand), Delete has nothing to do, but the version record for it
// must still be dropped or it is kept for the lifetime of the process.
func TestObjectWatcher_DeleteDropsRecordWhenObjectAlreadyGone(t *testing.T) {
	h := newWatcherHarness(t)
	if err := h.watcher.Create(context.TODO(), testCluster, newPod("web", true)); err != nil {
		t.Fatal(err)
	}
	if !h.hasRecord("web") {
		t.Fatal("precondition: version record not set by Create()")
	}
	// Let the cache see the pod first, so the absence check below can't pass
	// before the Add event is even processed.
	h.waitForCache(t, "web", true)

	if err := h.member.Resource(podGVR).Namespace(metav1.NamespaceDefault).Delete(context.TODO(), "web", metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	h.waitForCache(t, "web", false)

	if err := h.watcher.Delete(context.TODO(), testCluster, newPod("web", true)); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	if h.hasRecord("web") {
		t.Error("version record leaked for an object that was already gone from the member cluster")
	}
}
