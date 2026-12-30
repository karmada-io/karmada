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

package top

import (
	"bytes"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	metricsapi "k8s.io/metrics/pkg/apis/metrics"
)

func TestPrintPodMetricsSumAlignment(t *testing.T) {
	metrics := []metricsapi.PodMetrics{{
		ObjectMeta: metav1.ObjectMeta{Name: "example-pod", Namespace: "example-namespace"},
		Containers: []metricsapi.ContainerMetrics{{
			Name: "example-container",
			Usage: corev1.ResourceList{
				corev1.ResourceCPU:    resource.MustParse("125m"),
				corev1.ResourceMemory: resource.MustParse("16Mi"),
			},
		}},
	}}

	tests := []struct {
		name            string
		printContainers bool
		withNamespace   bool
		noHeaders       bool
	}{
		{name: "with headers", printContainers: true, withNamespace: true},
		{name: "without headers", noHeaders: true},
		{name: "all namespaces without headers", withNamespace: true, noHeaders: true},
		{name: "containers without headers", printContainers: true, noHeaders: true},
		{name: "containers and namespaces without headers", printContainers: true, withNamespace: true, noHeaders: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			if err := NewTopCmdPrinter(&out).PrintPodMetrics(metrics, tt.printContainers, tt.withNamespace, tt.noHeaders, "", true); err != nil {
				t.Fatalf("PrintPodMetrics() failed: %v", err)
			}
			lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
			if len(lines) < 3 {
				t.Fatalf("expected a metrics row, separator and total, got %q", out.String())
			}
			row, separator, total := lines[len(lines)-3], lines[len(lines)-2], lines[len(lines)-1]
			cpuCol, memoryCol := strings.Index(row, "125m"), strings.Index(row, "16Mi")
			if cpuCol < 0 || memoryCol < 0 || strings.Index(total, "125m") != cpuCol ||
				strings.Index(total, "16Mi") != memoryCol || strings.Index(separator, "________") != cpuCol ||
				strings.LastIndex(separator, "________") != memoryCol {
				t.Fatalf("expected the separators and totals under the CPU and memory columns, got:\n%s", out.String())
			}
		})
	}
}
