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

package register

import (
	"slices"
	"testing"
)

func TestMakeKarmadaAgentDeployment_ReportSecrets(t *testing.T) {
	tests := []struct {
		name          string
		reportSecrets []string
		want          string
	}{
		{name: "both secrets", reportSecrets: []string{"KubeCredentials", "KubeImpersonator"}, want: "--report-secrets=KubeCredentials,KubeImpersonator"},
		{name: "no secrets", reportSecrets: []string{"None"}, want: "--report-secrets=None"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			o := &CommandRegisterOption{ReportSecrets: tt.reportSecrets}
			command := o.makeKarmadaAgentDeployment().Spec.Template.Spec.Containers[0].Command
			if !slices.Contains(command, tt.want) {
				t.Errorf("karmada-agent command %v does not contain %q", command, tt.want)
			}
		})
	}
}

func TestValidate_ReportSecrets(t *testing.T) {
	tests := []struct {
		reportSecrets []string
		wantErr       bool
	}{
		{reportSecrets: nil},
		{reportSecrets: []string{"KubeCredentials", "KubeImpersonator"}},
		{reportSecrets: []string{"KubeImpersonator"}},
		{reportSecrets: []string{"None"}},
		{reportSecrets: []string{"None", "KubeCredentials"}, wantErr: true},
		{reportSecrets: []string{"kubecredentials"}, wantErr: true},
	}
	for _, tt := range tests {
		o := &CommandRegisterOption{
			ClusterName:    "member1",
			BootstrapToken: &BootstrapTokenDiscovery{Token: "abcdef.0123456789abcdef", UnsafeSkipCAVerification: true},
			ReportSecrets:  tt.reportSecrets,
		}
		if err := o.Validate(); (err != nil) != tt.wantErr {
			t.Errorf("Validate() with --report-secrets=%v returned error %v, wantErr %v", tt.reportSecrets, err, tt.wantErr)
		}
	}
}
