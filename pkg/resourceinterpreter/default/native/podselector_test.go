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

package native

import (
	"testing"

	"github.com/stretchr/testify/assert"
	appsv1 "k8s.io/api/apps/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	configv1alpha1 "github.com/karmada-io/karmada/pkg/apis/config/v1alpha1"
	"github.com/karmada-io/karmada/pkg/util/helper"
)

func Test_deployPodSelector(t *testing.T) {
	selector := &metav1.LabelSelector{
		MatchLabels: map[string]string{"app": "nginx"},
		MatchExpressions: []metav1.LabelSelectorRequirement{
			{Key: "tier", Operator: metav1.LabelSelectorOpIn, Values: []string{"frontend"}},
		},
	}
	object := &appsv1.Deployment{
		TypeMeta: metav1.TypeMeta{APIVersion: "apps/v1", Kind: "Deployment"},
		Spec:     appsv1.DeploymentSpec{Selector: selector},
	}

	unstructuredObject, err := helper.ToUnstructured(object)
	if err != nil {
		t.Fatalf("Failed to transform object, error: %v", err)
	}

	got, err := deployPodSelector(unstructuredObject)
	assert.NoError(t, err)
	assert.Equal(t, selector, got)
}

func TestDefaultInterpreter_GetPodSelector(t *testing.T) {
	interpreter := NewDefaultInterpreter()

	deploy, err := helper.ToUnstructured(&appsv1.Deployment{
		TypeMeta: metav1.TypeMeta{APIVersion: "apps/v1", Kind: "Deployment"},
		Spec:     appsv1.DeploymentSpec{Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "nginx"}}},
	})
	assert.NoError(t, err)

	assert.True(t, interpreter.HookEnabled(deploy.GroupVersionKind(), configv1alpha1.InterpreterOperationInterpretPodSelector))
	got, err := interpreter.GetPodSelector(deploy)
	assert.NoError(t, err)
	assert.Equal(t, &metav1.LabelSelector{MatchLabels: map[string]string{"app": "nginx"}}, got)

	rs, err := helper.ToUnstructured(&appsv1.ReplicaSet{
		TypeMeta: metav1.TypeMeta{APIVersion: "apps/v1", Kind: "ReplicaSet"},
	})
	assert.NoError(t, err)

	assert.False(t, interpreter.HookEnabled(rs.GroupVersionKind(), configv1alpha1.InterpreterOperationInterpretPodSelector))
	_, err = interpreter.GetPodSelector(rs)
	assert.Error(t, err)
}

func TestDefaultInterpreter_GetStatefulSetPodSelector(t *testing.T) {
	tests := []struct {
		name         string
		spec         map[string]any
		wantSelector *metav1.LabelSelector
		wantErr      bool
	}{
		{
			name: "labels and expressions",
			spec: map[string]any{
				"selector": map[string]any{
					"matchLabels": map[string]any{"app": "database"},
					"matchExpressions": []any{
						map[string]any{"key": "tier", "operator": "In", "values": []any{"backend"}},
					},
				},
			},
			wantSelector: &metav1.LabelSelector{
				MatchLabels: map[string]string{"app": "database"},
				MatchExpressions: []metav1.LabelSelectorRequirement{
					{Key: "tier", Operator: metav1.LabelSelectorOpIn, Values: []string{"backend"}},
				},
			},
		},
		{
			name: "missing selector",
			spec: map[string]any{},
		},
		{
			name:         "empty selector",
			spec:         map[string]any{"selector": map[string]any{}},
			wantSelector: &metav1.LabelSelector{},
		},
		{
			name:    "malformed selector",
			spec:    map[string]any{"selector": "invalid"},
			wantErr: true,
		},
	}

	interpreter := NewDefaultInterpreter()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			object := &unstructured.Unstructured{Object: map[string]any{
				"apiVersion": "apps/v1",
				"kind":       "StatefulSet",
				"spec":       tt.spec,
			}}

			assert.True(t, interpreter.HookEnabled(object.GroupVersionKind(), configv1alpha1.InterpreterOperationInterpretPodSelector))
			got, err := interpreter.GetPodSelector(object)
			if tt.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
			assert.Equal(t, tt.wantSelector, got)
		})
	}
}
