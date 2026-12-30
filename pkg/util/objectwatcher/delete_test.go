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
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	clienttesting "k8s.io/client-go/testing"
	"k8s.io/client-go/tools/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/karmada-io/karmada/pkg/util"
	"github.com/karmada-io/karmada/pkg/util/fedinformer/genericmanager"
	fakeinformer "github.com/karmada-io/karmada/pkg/util/fedinformer/genericmanager/testing"
)

func TestDeleteChecksCacheBeforeBuildingClient(t *testing.T) {
	clientErr := errors.New("member credentials unavailable")
	getErr := apierrors.NewServiceUnavailable("member API unavailable")
	tests := []struct {
		name            string
		cached          bool
		managed         bool
		memberExists    bool
		clientErr       error
		getErr          error
		wantErr         error
		wantClientCalls int
		wantGets        int
		wantDeletes     int
	}{
		{name: "cached unmanaged object needs no credentials", cached: true, memberExists: true, clientErr: clientErr},
		{name: "cached managed object is deleted without a GET", cached: true, managed: true, memberExists: true, wantClientCalls: 1, wantDeletes: 1},
		{name: "cached managed object needs credentials", cached: true, managed: true, memberExists: true, clientErr: clientErr, wantErr: clientErr, wantClientCalls: 1},
		{name: "cache miss needs credentials", clientErr: clientErr, wantErr: clientErr, wantClientCalls: 1},
		{name: "cache miss finds managed object", managed: true, memberExists: true, wantClientCalls: 1, wantGets: 1, wantDeletes: 1},
		{name: "cache miss finds unmanaged object", memberExists: true, wantClientCalls: 1, wantGets: 1},
		{name: "object absent from member too", wantClientCalls: 1, wantGets: 1},
		{name: "live GET failure is retried", getErr: getErr, wantErr: getErr, wantClientCalls: 1, wantGets: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			const cluster = "member1"
			gvr := corev1.SchemeGroupVersion.WithResource("pods")
			pod := &unstructured.Unstructured{Object: map[string]any{
				"apiVersion": "v1", "kind": "Pod",
				"metadata": map[string]any{"name": "web", "namespace": "default"},
			}}
			if tt.managed {
				pod.SetLabels(map[string]string{util.ManagedByKarmadaLabel: util.ManagedByKarmadaLabelValue})
			}

			indexer := cache.NewIndexer(cache.MetaNamespaceKeyFunc, cache.Indexers{})
			if tt.cached {
				require.NoError(t, indexer.Add(pod.DeepCopy()))
			}
			single := fakeinformer.NewFakeSingleClusterManager(true, false, func(schema.GroupVersionResource) cache.GenericLister {
				return cache.NewGenericLister(indexer, gvr.GroupResource())
			})
			manager := fakeinformer.NewFakeMultiClusterInformerManager(map[string]genericmanager.SingleClusterInformerManager{cluster: single})
			mapper := meta.NewDefaultRESTMapper([]schema.GroupVersion{corev1.SchemeGroupVersion})
			mapper.Add(corev1.SchemeGroupVersion.WithKind("Pod"), meta.RESTScopeNamespace)
			member := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme())
			if tt.memberExists {
				require.NoError(t, member.Tracker().Create(gvr, pod.DeepCopy(), pod.GetNamespace()))
			}
			if tt.getErr != nil {
				member.PrependReactor("get", "pods", func(clienttesting.Action) (bool, runtime.Object, error) {
					return true, nil, tt.getErr
				})
			}
			clientCalls := 0
			watcher := NewObjectWatcher(nil, mapper,
				func(string, client.Client, *util.ClientOption) (*util.DynamicClusterClient, error) {
					clientCalls++
					if tt.clientErr != nil {
						return nil, tt.clientErr
					}
					return &util.DynamicClusterClient{ClusterName: cluster, DynamicClientSet: member}, nil
				}, nil, nil, manager)

			err := watcher.Delete(t.Context(), cluster, pod.DeepCopy())
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tt.wantClientCalls, clientCalls)
			gets, deletes := 0, 0
			for _, action := range member.Actions() {
				switch action.GetVerb() {
				case "get":
					gets++
				case "delete":
					deletes++
					deleteAction := action.(clienttesting.DeleteAction)
					require.NotNil(t, deleteAction.GetDeleteOptions().PropagationPolicy)
					assert.Equal(t, metav1.DeletePropagationBackground, *deleteAction.GetDeleteOptions().PropagationPolicy)
				}
			}
			assert.Equal(t, tt.wantGets, gets, "live GET count")
			assert.Equal(t, tt.wantDeletes, deletes, "member DELETE count")
			_, err = member.Tracker().Get(gvr, pod.GetNamespace(), pod.GetName())
			if tt.memberExists && tt.wantDeletes == 0 {
				require.NoError(t, err, "unmanaged or failed resource must remain")
			} else {
				assert.True(t, apierrors.IsNotFound(err), "deleted or absent resource: %v", err)
			}
		})
	}
}
