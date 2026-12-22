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

package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/karmada-io/karmada/pkg/estimator/pb"
)

func TestMockEstimatorClientCallOptions(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name string
		run  func(t *testing.T, opts []grpc.CallOption, expectedOpts []any)
	}{
		{
			name: "MaxAvailableReplicas",
			run: func(t *testing.T, opts []grpc.CallOption, expectedOpts []any) {
				request := &pb.MaxAvailableReplicasRequest{Cluster: "member1"}
				response := &pb.MaxAvailableReplicasResponse{MaxReplicas: 3}
				client := NewMockEstimatorClient(t)
				client.EXPECT().MaxAvailableReplicas(ctx, request, expectedOpts...).
					Run(func(_ context.Context, _ *pb.MaxAvailableReplicasRequest, got ...grpc.CallOption) {
						require.Equal(t, opts, got)
					}).Return(response, nil).Once()
				actual, err := client.MaxAvailableReplicas(ctx, request, opts...)
				require.NoError(t, err)
				require.Same(t, response, actual)
			},
		},
		{
			name: "MaxAvailableComponentSets",
			run: func(t *testing.T, opts []grpc.CallOption, expectedOpts []any) {
				request := &pb.MaxAvailableComponentSetsRequest{Cluster: "member1"}
				response := &pb.MaxAvailableComponentSetsResponse{MaxSets: 3}
				client := NewMockEstimatorClient(t)
				client.EXPECT().MaxAvailableComponentSets(ctx, request, expectedOpts...).
					Run(func(_ context.Context, _ *pb.MaxAvailableComponentSetsRequest, got ...grpc.CallOption) {
						require.Equal(t, opts, got)
					}).Return(response, nil).Once()
				actual, err := client.MaxAvailableComponentSets(ctx, request, opts...)
				require.NoError(t, err)
				require.Same(t, response, actual)
			},
		},
		{
			name: "GetUnschedulableReplicas",
			run: func(t *testing.T, opts []grpc.CallOption, expectedOpts []any) {
				request := &pb.UnschedulableReplicasRequest{Cluster: "member1"}
				response := &pb.UnschedulableReplicasResponse{}
				client := NewMockEstimatorClient(t)
				client.EXPECT().GetUnschedulableReplicas(ctx, request, expectedOpts...).
					Run(func(_ context.Context, _ *pb.UnschedulableReplicasRequest, got ...grpc.CallOption) {
						require.Equal(t, opts, got)
					}).Return(response, nil).Once()
				actual, err := client.GetUnschedulableReplicas(ctx, request, opts...)
				require.NoError(t, err)
				require.Same(t, response, actual)
			},
		},
		{
			name: "SelectVictims",
			run: func(t *testing.T, opts []grpc.CallOption, expectedOpts []any) {
				request := &pb.SelectVictimsRequest{Cluster: "member1"}
				response := &pb.SelectVictimsResponse{Feasible: true}
				client := NewMockEstimatorClient(t)
				client.EXPECT().SelectVictims(ctx, request, expectedOpts...).
					Run(func(_ context.Context, _ *pb.SelectVictimsRequest, got ...grpc.CallOption) {
						require.Equal(t, opts, got)
					}).Return(response, nil).Once()
				actual, err := client.SelectVictims(ctx, request, opts...)
				require.NoError(t, err)
				require.Same(t, response, actual)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, opts := range [][]grpc.CallOption{{}, {grpc.WaitForReady(true), grpc.MaxCallRecvMsgSize(1024)}} {
				expectedOpts := make([]any, len(opts))
				for i := range opts {
					expectedOpts[i] = opts[i]
				}
				tt.run(t, opts, expectedOpts)
			}
		})
	}
}

func TestMockEstimatorClientSelectVictimsRunAndReturn(t *testing.T) {
	ctx := context.Background()
	request := &pb.SelectVictimsRequest{Cluster: "member1"}
	opts := []grpc.CallOption{grpc.WaitForReady(true), grpc.MaxCallRecvMsgSize(1024)}
	wantErr := status.Error(codes.Unavailable, "estimator unavailable")
	client := NewMockEstimatorClient(t)
	client.EXPECT().SelectVictims(ctx, request, opts[0], opts[1]).
		RunAndReturn(func(gotCtx context.Context, gotRequest *pb.SelectVictimsRequest, gotOpts ...grpc.CallOption) (*pb.SelectVictimsResponse, error) {
			require.Equal(t, ctx, gotCtx)
			require.Same(t, request, gotRequest)
			require.Equal(t, opts, gotOpts)
			return nil, wantErr
		}).Once()
	actual, err := client.SelectVictims(ctx, request, opts...)
	require.Nil(t, actual)
	require.ErrorIs(t, err, wantErr)
}
