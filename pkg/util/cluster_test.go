/*
Copyright 2022 The Karmada Authors.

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

package util

import (
	"reflect"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"

	clusterv1alpha1 "github.com/karmada-io/karmada/pkg/apis/cluster/v1alpha1"
	karmadaclientset "github.com/karmada-io/karmada/pkg/generated/clientset/versioned"
	karmadaclientsetfake "github.com/karmada-io/karmada/pkg/generated/clientset/versioned/fake"
	"github.com/karmada-io/karmada/pkg/util/gclient"
)

func newCluster(name string) *clusterv1alpha1.Cluster {
	return &clusterv1alpha1.Cluster{
		ObjectMeta: metav1.ObjectMeta{
			Name: name,
		},
		Spec:   clusterv1alpha1.ClusterSpec{},
		Status: clusterv1alpha1.ClusterStatus{},
	}
}

func withAPIEndPoint(cluster *clusterv1alpha1.Cluster, apiEndPoint string) *clusterv1alpha1.Cluster {
	cluster.Spec.APIEndpoint = apiEndPoint
	return cluster
}

func withSyncMode(cluster *clusterv1alpha1.Cluster, syncMode clusterv1alpha1.ClusterSyncMode) *clusterv1alpha1.Cluster {
	cluster.Spec.SyncMode = syncMode
	return cluster
}

func TestCreateOrUpdateClusterObject(t *testing.T) {
	type args struct {
		controlPlaneClient karmadaclientset.Interface
		clusterObj         *clusterv1alpha1.Cluster
		mutate             func(*clusterv1alpha1.Cluster)
	}
	tests := []struct {
		name    string
		args    args
		want    *clusterv1alpha1.Cluster
		wantErr bool
	}{
		{
			name: "cluster exist, and update cluster",
			args: args{
				controlPlaneClient: karmadaclientsetfake.NewClientset(withAPIEndPoint(newCluster(ClusterMember1), "https://127.0.0.1:6443")),
				clusterObj:         newCluster(ClusterMember1),
				mutate: func(cluster *clusterv1alpha1.Cluster) {
					cluster.Spec.SyncMode = clusterv1alpha1.Pull
				},
			},
			want: withSyncMode(withAPIEndPoint(newCluster(ClusterMember1), "https://127.0.0.1:6443"), clusterv1alpha1.Pull),
		},
		{
			name: "cluster exist and equal, not update",
			args: args{
				controlPlaneClient: karmadaclientsetfake.NewClientset(withSyncMode(withAPIEndPoint(newCluster(ClusterMember1), "https://127.0.0.1:6443"), clusterv1alpha1.Pull)),
				clusterObj:         withSyncMode(withAPIEndPoint(newCluster(ClusterMember1), "https://127.0.0.1:6443"), clusterv1alpha1.Pull),
				mutate: func(cluster *clusterv1alpha1.Cluster) {
					cluster.Spec.SyncMode = clusterv1alpha1.Pull
				},
			},
			want: withSyncMode(withAPIEndPoint(newCluster(ClusterMember1), "https://127.0.0.1:6443"), clusterv1alpha1.Pull),
		},
		{
			name: "cluster not exist, and create cluster",
			args: args{
				controlPlaneClient: karmadaclientsetfake.NewClientset(),
				clusterObj:         newCluster(ClusterMember1),
				mutate: func(cluster *clusterv1alpha1.Cluster) {
					cluster.Spec.SyncMode = clusterv1alpha1.Pull
				},
			},
			want: withSyncMode(newCluster(ClusterMember1), clusterv1alpha1.Pull),
		},
		{
			name: "get cluster error",
			args: args{
				controlPlaneClient: func() karmadaclientset.Interface {
					c := karmadaclientsetfake.NewClientset()
					c.PrependReactor("get", "*", errorAction)
					return c
				}(),
				clusterObj: newCluster(ClusterMember1),
				mutate: func(cluster *clusterv1alpha1.Cluster) {
					cluster.Spec.SyncMode = clusterv1alpha1.Pull
				},
			},
			wantErr: true,
			want:    nil,
		},
		{
			name: "create cluster error",
			args: args{
				controlPlaneClient: func() karmadaclientset.Interface {
					c := karmadaclientsetfake.NewClientset()
					c.PrependReactor("create", "*", errorAction)
					return c
				}(),
				clusterObj: newCluster(ClusterMember1),
				mutate: func(cluster *clusterv1alpha1.Cluster) {
					cluster.Spec.SyncMode = clusterv1alpha1.Pull
				},
			},
			wantErr: true,
			want:    nil,
		},
		{
			name: "update cluster error",
			args: args{
				controlPlaneClient: func() karmadaclientset.Interface {
					c := karmadaclientsetfake.NewClientset(withAPIEndPoint(newCluster(ClusterMember1), "https://127.0.0.1:6443"))
					c.PrependReactor("update", "*", errorAction)
					return c
				}(),
				clusterObj: newCluster(ClusterMember1),
				mutate: func(cluster *clusterv1alpha1.Cluster) {
					cluster.Spec.SyncMode = clusterv1alpha1.Pull
				},
			},
			wantErr: true,
			want:    nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := CreateOrUpdateClusterObject(tt.args.controlPlaneClient, tt.args.clusterObj, tt.args.mutate)
			if (err != nil) != tt.wantErr {
				t.Errorf("CreateOrUpdateClusterObject() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if got != nil {
				// remove fields injected by fake client
				got.TypeMeta = metav1.TypeMeta{}
				got.ResourceVersion = ""
				got.UID = ""
				got.Generation = 0
				got.ManagedFields = nil
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("CreateOrUpdateClusterObject() got = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestClusterRegisterOption_IsKubeCredentialsEnabled(t *testing.T) {
	type fields struct {
		ReportSecrets []string
	}
	tests := []struct {
		name   string
		fields fields
		want   bool
	}{
		{
			name: "secrets empty",
			fields: fields{
				ReportSecrets: nil,
			},
			want: false,
		},
		{
			name: "secrets are [None]",
			fields: fields{
				ReportSecrets: []string{None},
			},
			want: false,
		},
		{
			name: "secrets are [KubeCredentials]",
			fields: fields{
				ReportSecrets: []string{KubeCredentials},
			},
			want: true,
		},
		{
			name: "secrets are [None,KubeCredentials]",
			fields: fields{
				ReportSecrets: []string{None, KubeCredentials},
			},
			want: true,
		},
		{
			name: "secrets are [None,None]",
			fields: fields{
				ReportSecrets: []string{None, None},
			},
			want: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := ClusterRegisterOption{
				ReportSecrets: tt.fields.ReportSecrets,
			}
			if got := r.IsKubeCredentialsEnabled(); got != tt.want {
				t.Errorf("IsKubeCredentialsEnabled() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestClusterRegisterOption_IsKubeImpersonatorEnabled(t *testing.T) {
	type fields struct {
		ReportSecrets []string
	}
	tests := []struct {
		name   string
		fields fields
		want   bool
	}{
		{
			name: "secrets empty",
			fields: fields{
				ReportSecrets: nil,
			},
			want: false,
		},
		{
			name: "secrets are [None]",
			fields: fields{
				ReportSecrets: []string{None},
			},
			want: false,
		},
		{
			name: "secrets are [KubeImpersonator]",
			fields: fields{
				ReportSecrets: []string{KubeImpersonator},
			},
			want: true,
		},
		{
			name: "secrets are [None,KubeImpersonator]",
			fields: fields{
				ReportSecrets: []string{None, KubeImpersonator},
			},
			want: true,
		},
		{
			name: "secrets are [None,None]",
			fields: fields{
				ReportSecrets: []string{None, None},
			},
			want: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := ClusterRegisterOption{
				ReportSecrets: tt.fields.ReportSecrets,
			}
			if got := r.IsKubeImpersonatorEnabled(); got != tt.want {
				t.Errorf("IsKubeImpersonatorEnabled() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestClusterRegisterOption_ValidateCluster(t *testing.T) {
	registeredClusterList := &clusterv1alpha1.ClusterList{
		Items: []clusterv1alpha1.Cluster{
			{
				Spec: clusterv1alpha1.ClusterSpec{
					ID: "1",
				},
				ObjectMeta: metav1.ObjectMeta{
					Name: "member1",
				},
			},
			{
				Spec: clusterv1alpha1.ClusterSpec{
					ID: "2",
				},
				ObjectMeta: metav1.ObjectMeta{
					Name: "member2",
				},
			},
			{
				Spec: clusterv1alpha1.ClusterSpec{
					ID: "3",
				},
				ObjectMeta: metav1.ObjectMeta{
					Name: "member3",
				},
			},
		},
	}

	testItems := []struct {
		name                    string
		clusterList             *clusterv1alpha1.ClusterList
		opts                    ClusterRegisterOption
		expectedClusterIDUsed   bool
		expectedClusterNameUsed bool
		expectedSameCluster     bool
	}{
		{
			name:        "registering a brand new cluster",
			clusterList: registeredClusterList,
			opts: ClusterRegisterOption{
				ClusterID:   "4",
				ClusterName: "member4",
			},
			expectedClusterIDUsed:   false,
			expectedClusterNameUsed: false,
			expectedSameCluster:     false,
		},
		{
			name:        "clusterName is used",
			clusterList: registeredClusterList,
			opts: ClusterRegisterOption{
				ClusterID:   "4",
				ClusterName: "member2",
			},
			expectedClusterIDUsed:   false,
			expectedClusterNameUsed: true,
			expectedSameCluster:     false,
		},
		{
			name:        "clusterID is used",
			clusterList: registeredClusterList,
			opts: ClusterRegisterOption{
				ClusterID:   "2",
				ClusterName: "member4",
			},
			expectedClusterIDUsed:   true,
			expectedClusterNameUsed: false,
			expectedSameCluster:     false,
		},
		{
			name:        "the same cluster",
			clusterList: registeredClusterList,
			opts: ClusterRegisterOption{
				ClusterID:   "2",
				ClusterName: "member2",
			},
			expectedClusterIDUsed:   true,
			expectedClusterNameUsed: true,
			expectedSameCluster:     true,
		},
	}

	for _, item := range testItems {
		t.Run(item.name, func(t *testing.T) {
			clusterIDUsed, clusterNameUsed, sameCluster := item.opts.validateCluster(item.clusterList)
			if clusterIDUsed != item.expectedClusterIDUsed {
				t.Errorf("clusterNameUsed = %v, want %v", clusterIDUsed, item.expectedClusterIDUsed)
			}
			if clusterNameUsed != item.expectedClusterNameUsed {
				t.Errorf("clusterNameUsed = %v, want %v", clusterNameUsed, item.expectedClusterNameUsed)
			}
			if sameCluster != item.expectedSameCluster {
				t.Errorf("clusterNameUsed = %v, want %v", sameCluster, item.expectedSameCluster)
			}
		})
	}
}

func TestCreateClusterObject(t *testing.T) {
	type args struct {
		controlPlaneClient karmadaclientset.Interface
		clusterObj         *clusterv1alpha1.Cluster
	}
	tests := []struct {
		name    string
		args    args
		want    *clusterv1alpha1.Cluster
		wantErr bool
	}{
		{
			name: "cluster not exit, and create it",
			args: args{
				controlPlaneClient: karmadaclientsetfake.NewClientset(),
				clusterObj:         newCluster("test"),
			},
			want:    newCluster("test"),
			wantErr: false,
		},
		{
			name: "cluster exits, and return error",
			args: args{
				controlPlaneClient: karmadaclientsetfake.NewClientset(newCluster("test")),
				clusterObj:         newCluster("test"),
			},
			want:    newCluster("test"),
			wantErr: true,
		},
		{
			name: "get cluster error",
			args: args{
				controlPlaneClient: func() karmadaclientset.Interface {
					c := karmadaclientsetfake.NewClientset()
					c.PrependReactor("get", "*", errorAction)
					return c
				}(),
				clusterObj: newCluster("test"),
			},
			want:    nil,
			wantErr: true,
		},
		{
			name: "create cluster error",
			args: args{
				controlPlaneClient: func() karmadaclientset.Interface {
					c := karmadaclientsetfake.NewClientset()
					c.PrependReactor("create", "*", errorAction)
					return c
				}(),
				clusterObj: newCluster("test"),
			},
			want:    nil,
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := CreateClusterObject(tt.args.controlPlaneClient, tt.args.clusterObj)
			if (err != nil) != tt.wantErr {
				t.Errorf("CreateClusterObject() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if got != nil {
				// remove fields injected by fake client
				got.TypeMeta = metav1.TypeMeta{}
				got.ResourceVersion = ""
				got.UID = ""
				got.Generation = 0
				got.ManagedFields = nil
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("CreateClusterObject() got = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestGetCluster(t *testing.T) {
	type args struct {
		hostClient  client.Client
		clusterName string
	}
	tests := []struct {
		name    string
		args    args
		want    *clusterv1alpha1.Cluster
		wantErr bool
	}{
		{
			name: "cluster not found",
			args: args{
				hostClient:  fakeclient.NewClientBuilder().Build(),
				clusterName: "test",
			},
			want:    nil,
			wantErr: true,
		},
		{
			name: "cluster get success",
			args: args{
				hostClient:  fakeclient.NewClientBuilder().WithScheme(gclient.NewSchema()).WithObjects(newCluster("test")).Build(),
				clusterName: "test",
			},
			want:    newCluster("test"),
			wantErr: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := GetCluster(tt.args.hostClient, tt.args.clusterName)
			if (err != nil) != tt.wantErr {
				t.Errorf("GetCluster() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if got != nil {
				// remove fields injected by fake client
				got.TypeMeta = metav1.TypeMeta{}
				got.ResourceVersion = ""
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("GetCluster() got = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestObtainClusterID(t *testing.T) {
	type args struct {
		clusterKubeClient kubernetes.Interface
	}
	tests := []struct {
		name    string
		args    args
		want    string
		wantErr bool
	}{
		{
			name: "namespace not exist",
			args: args{
				clusterKubeClient: fake.NewClientset(),
			},
			want:    "",
			wantErr: true,
		},
		{
			name: "namespace exists",
			args: args{
				clusterKubeClient: fake.NewClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: metav1.NamespaceSystem, UID: "123"}}),
			},
			want:    "123",
			wantErr: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ObtainClusterID(tt.args.clusterKubeClient)
			if (err != nil) != tt.wantErr {
				t.Errorf("ObtainClusterID() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if got != tt.want {
				t.Errorf("ObtainClusterID() got = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestGetClusterSet(t *testing.T) {
	tests := []struct {
		name       string
		hostClient client.Client
		want       sets.Set[string]
		wantErr    bool
	}{
		{
			name:       "empty cluster list",
			hostClient: fakeclient.NewClientBuilder().WithScheme(gclient.NewSchema()).Build(),
			want:       sets.New[string](),
			wantErr:    false,
		},
		{
			name: "multiple clusters exist",
			hostClient: fakeclient.NewClientBuilder().WithScheme(gclient.NewSchema()).WithObjects(
				newCluster("member1"),
				newCluster("member2"),
			).Build(),
			want:    sets.New[string]("member1", "member2"),
			wantErr: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := GetClusterSet(tt.hostClient)
			if (err != nil) != tt.wantErr {
				t.Errorf("GetClusterSet() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("GetClusterSet() got = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestGetClusterWithKarmadaClient(t *testing.T) {
	type args struct {
		client karmadaclientset.Interface
		name   string
	}
	tests := []struct {
		name       string
		args       args
		want       *clusterv1alpha1.Cluster
		wantExists bool
		wantErr    bool
	}{
		{
			name: "cluster exists",
			args: args{
				client: karmadaclientsetfake.NewClientset(newCluster("member1")),
				name:   "member1",
			},
			want:       newCluster("member1"),
			wantExists: true,
			wantErr:    false,
		},
		{
			name: "cluster not found",
			args: args{
				client: karmadaclientsetfake.NewClientset(),
				name:   "nonexistent",
			},
			want:       nil,
			wantExists: false,
			wantErr:    false,
		},
		{
			name: "client error",
			args: args{
				client: func() karmadaclientset.Interface {
					c := karmadaclientsetfake.NewClientset()
					c.PrependReactor("get", "*", errorAction)
					return c
				}(),
				name: "member1",
			},
			want:       nil,
			wantExists: false,
			wantErr:    true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, exists, err := GetClusterWithKarmadaClient(tt.args.client, tt.args.name)
			if (err != nil) != tt.wantErr {
				t.Errorf("GetClusterWithKarmadaClient() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if exists != tt.wantExists {
				t.Errorf("GetClusterWithKarmadaClient() exists = %v, wantExists %v", exists, tt.wantExists)
			}
			if got != nil {
				// remove fields injected by fake client
				got.TypeMeta = metav1.TypeMeta{}
				got.ResourceVersion = ""
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("GetClusterWithKarmadaClient() got = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestIsClusterReady(t *testing.T) {
	tests := []struct {
		name          string
		clusterStatus *clusterv1alpha1.ClusterStatus
		want          bool
	}{
		{
			name: "ready condition is True",
			clusterStatus: &clusterv1alpha1.ClusterStatus{
				Conditions: []metav1.Condition{
					{
						Type:   clusterv1alpha1.ClusterConditionReady,
						Status: metav1.ConditionTrue,
					},
				},
			},
			want: true,
		},
		{
			name: "ready condition is False",
			clusterStatus: &clusterv1alpha1.ClusterStatus{
				Conditions: []metav1.Condition{
					{
						Type:   clusterv1alpha1.ClusterConditionReady,
						Status: metav1.ConditionFalse,
					},
				},
			},
			want: false,
		},
		{
			name: "ready condition is Unknown",
			clusterStatus: &clusterv1alpha1.ClusterStatus{
				Conditions: []metav1.Condition{
					{
						Type:   clusterv1alpha1.ClusterConditionReady,
						Status: metav1.ConditionUnknown,
					},
				},
			},
			want: false,
		},
		{
			name: "no conditions present",
			clusterStatus: &clusterv1alpha1.ClusterStatus{
				Conditions: []metav1.Condition{},
			},
			want: false,
		},
		{
			name: "multiple conditions with Ready True",
			clusterStatus: &clusterv1alpha1.ClusterStatus{
				Conditions: []metav1.Condition{
					{
						Type:   "ClusterHealthy",
						Status: metav1.ConditionTrue,
					},
					{
						Type:   clusterv1alpha1.ClusterConditionReady,
						Status: metav1.ConditionTrue,
					},
				},
			},
			want: true,
		},
		{
			name: "multiple conditions with Ready False",
			clusterStatus: &clusterv1alpha1.ClusterStatus{
				Conditions: []metav1.Condition{
					{
						Type:   "ClusterHealthy",
						Status: metav1.ConditionTrue,
					},
					{
						Type:   clusterv1alpha1.ClusterConditionReady,
						Status: metav1.ConditionFalse,
					},
				},
			},
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsClusterReady(tt.clusterStatus); got != tt.want {
				t.Errorf("IsClusterReady() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestClusterAccessCredentialChanged(t *testing.T) {
	baseSpec := clusterv1alpha1.ClusterSpec{
		APIEndpoint:                 "https://127.0.0.1:6443",
		InsecureSkipTLSVerification: false,
		ProxyURL:                    "http://proxy.example.com:8080",
		ProxyHeader: map[string]string{
			"Authorization": "Bearer token",
		},
		SyncMode: clusterv1alpha1.Push,
	}

	tests := []struct {
		name    string
		newSpec clusterv1alpha1.ClusterSpec
		oldSpec clusterv1alpha1.ClusterSpec
		want    bool
	}{
		{
			name:    "identical specs without credential change",
			newSpec: baseSpec,
			oldSpec: baseSpec,
			want:    false,
		},
		{
			name: "only non-credential fields changed",
			newSpec: func() clusterv1alpha1.ClusterSpec {
				s := baseSpec
				s.SyncMode = clusterv1alpha1.Pull
				return s
			}(),
			oldSpec: baseSpec,
			want:    false,
		},
		{
			name: "APIEndpoint changed",
			newSpec: func() clusterv1alpha1.ClusterSpec {
				s := baseSpec
				s.APIEndpoint = "https://192.168.1.100:6443"
				return s
			}(),
			oldSpec: baseSpec,
			want:    true,
		},
		{
			name: "InsecureSkipTLSVerification changed",
			newSpec: func() clusterv1alpha1.ClusterSpec {
				s := baseSpec
				s.InsecureSkipTLSVerification = true
				return s
			}(),
			oldSpec: baseSpec,
			want:    true,
		},
		{
			name: "ProxyURL changed",
			newSpec: func() clusterv1alpha1.ClusterSpec {
				s := baseSpec
				s.ProxyURL = "http://new-proxy.example.com:8080"
				return s
			}(),
			oldSpec: baseSpec,
			want:    true,
		},
		{
			name: "ProxyHeader value changed",
			newSpec: func() clusterv1alpha1.ClusterSpec {
				s := baseSpec
				s.ProxyHeader = map[string]string{
					"Authorization": "Bearer updated-token",
				}
				return s
			}(),
			oldSpec: baseSpec,
			want:    true,
		},
		{
			name: "ProxyHeader added new key",
			newSpec: func() clusterv1alpha1.ClusterSpec {
				s := baseSpec
				s.ProxyHeader = map[string]string{
					"Authorization": "Bearer token",
					"X-Custom":      "value",
				}
				return s
			}(),
			oldSpec: baseSpec,
			want:    true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ClusterAccessCredentialChanged(tt.newSpec, tt.oldSpec); got != tt.want {
				t.Errorf("ClusterAccessCredentialChanged() = %v, want %v", got, tt.want)
			}
		})
	}
}
