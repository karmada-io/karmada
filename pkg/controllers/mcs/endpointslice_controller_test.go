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

package mcs

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	discoveryv1 "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	controllerruntime "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	workv1alpha1 "github.com/karmada-io/karmada/pkg/apis/work/v1alpha1"
	workv1alpha2 "github.com/karmada-io/karmada/pkg/apis/work/v1alpha2"
	"github.com/karmada-io/karmada/pkg/util"
	"github.com/karmada-io/karmada/pkg/util/names"
)

func TestEndpointSliceControllerAddsMCSLabels(t *testing.T) {
	const serviceName = "serve"
	const sourceCluster = "member-east"
	source := &discoveryv1.EndpointSlice{
		TypeMeta:    metav1.TypeMeta{APIVersion: discoveryv1.SchemeGroupVersion.String(), Kind: "EndpointSlice"},
		ObjectMeta:  metav1.ObjectMeta{Namespace: "default", Name: "serve-ab123"},
		AddressType: discoveryv1.AddressTypeIPv4,
	}
	raw, err := json.Marshal(source)
	require.NoError(t, err)

	work := &workv1alpha1.Work{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: names.GenerateExecutionSpaceName(sourceCluster),
			Name:      "serve-ab123",
			Labels: map[string]string{
				util.ServiceNameLabel:             serviceName,
				workv1alpha2.WorkPermanentIDLabel: "source-work-id",
			},
		},
		Spec: workv1alpha1.WorkSpec{
			Workload: workv1alpha1.WorkloadTemplate{
				Manifests: []workv1alpha1.Manifest{{RawExtension: runtime.RawExtension{Raw: raw}}},
			},
		},
	}
	derived := &discoveryv1.EndpointSlice{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: source.Namespace,
			Name:      names.GenerateEndpointSliceName(source.Name, sourceCluster),
			Labels: map[string]string{
				discoveryv1.LabelServiceName:      names.GenerateDerivedServiceName(serviceName),
				discoveryv1.LabelManagedBy:        util.EndpointSliceControllerLabelValue,
				workv1alpha2.WorkPermanentIDLabel: "source-work-id",
			},
		},
		AddressType: discoveryv1.AddressTypeIPv4,
	}

	scheme := newTestScheme()
	require.NoError(t, discoveryv1.AddToScheme(scheme))
	controller := &EndpointSliceController{
		Client: fake.NewClientBuilder().WithScheme(scheme).WithObjects(work, derived).Build(),
	}
	_, err = controller.Reconcile(t.Context(), controllerruntime.Request{NamespacedName: client.ObjectKeyFromObject(work)})
	require.NoError(t, err)

	var updated discoveryv1.EndpointSlice
	require.NoError(t, controller.Get(t.Context(), client.ObjectKeyFromObject(derived), &updated))
	require.Equal(t, "serve", updated.Labels["multicluster.kubernetes.io/service-name"])
	require.Equal(t, "member-east", updated.Labels["multicluster.kubernetes.io/source-cluster"])
	require.Equal(t, "derived-serve", updated.Labels[discoveryv1.LabelServiceName])
	require.Equal(t, util.EndpointSliceControllerLabelValue, updated.Labels[discoveryv1.LabelManagedBy])
	require.Equal(t, "source-work-id", updated.Labels[workv1alpha2.WorkPermanentIDLabel])
}
