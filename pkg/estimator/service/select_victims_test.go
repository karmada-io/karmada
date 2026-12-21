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
	"errors"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/karmada-io/karmada/pkg/estimator/pb"
)

func TestSelectVictimsRPC(t *testing.T) {
	request := &pb.SelectVictimsRequest{
		Cluster:             "member1",
		PreemptorNamespace:  "team-a",
		PreemptorComponents: []*pb.Component{{Name: "worker", Replicas: 2}},
		Candidates: []*pb.VictimCandidate{
			{BindingName: "victim-b", Namespace: "team-a"},
			{BindingName: "victim-a", Namespace: "team-b"},
		},
	}
	tests := []struct {
		name     string
		response *pb.SelectVictimsResponse
		err      error
	}{
		{name: "success", response: &pb.SelectVictimsResponse{Feasible: true, SelectedVictims: []*pb.SelectedVictim{{BindingName: "victim-b", Namespace: "team-a"}}}},
		{name: "error", err: status.Error(codes.InvalidArgument, "invalid candidate selector")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			intercepted := make(chan *pb.SelectVictimsRequest, 1)
			methods := make(chan string, 1)
			interceptor := func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
				intercepted <- req.(*pb.SelectVictimsRequest)
				methods <- info.FullMethod
				return handler(ctx, req)
			}
			server := &selectVictimsTestServer{response: tt.response, err: tt.err}
			client := newEstimatorTestClient(t, server, grpc.UnaryInterceptor(interceptor))
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			actual, err := client.SelectVictims(ctx, request, grpc.WaitForReady(true))
			require.Equal(t, status.Code(tt.err), status.Code(err))
			if tt.err != nil {
				require.Nil(t, actual)
				require.Equal(t, status.Convert(tt.err).Message(), status.Convert(err).Message())
			} else {
				require.True(t, proto.Equal(tt.response, actual), "response must survive the RPC")
			}
			require.Len(t, intercepted, 1, "the registered RPC must pass through the interceptor")
			require.True(t, proto.Equal(request, <-intercepted), "request and candidate order must survive the RPC")
			require.Equal(t, Estimator_SelectVictims_FullMethodName, <-methods)
		})
	}
}

func TestSelectVictimsRPCUnimplemented(t *testing.T) {
	client := newEstimatorTestClient(t, UnimplementedEstimatorServer{})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	response, err := client.SelectVictims(ctx, &pb.SelectVictimsRequest{Cluster: "member1"})
	require.Equal(t, codes.Unimplemented, status.Code(err))
	require.Nil(t, response)
}

func TestSelectVictimsRPCDecodeError(t *testing.T) {
	wantErr := errors.New("invalid SelectVictims request")
	interceptor := func(context.Context, any, *grpc.UnaryServerInfo, grpc.UnaryHandler) (any, error) {
		t.Error("a request that failed to decode must not reach the interceptor")
		return nil, nil
	}
	response, err := _Estimator_SelectVictims_Handler(nil, context.Background(), func(any) error {
		return wantErr
	}, interceptor)
	require.ErrorIs(t, err, wantErr)
	require.Nil(t, response)
}

type selectVictimsTestServer struct {
	UnimplementedEstimatorServer
	response *pb.SelectVictimsResponse
	err      error
}

func (s *selectVictimsTestServer) SelectVictims(context.Context, *pb.SelectVictimsRequest) (*pb.SelectVictimsResponse, error) {
	return s.response, s.err
}

func newEstimatorTestClient(t *testing.T, implementation EstimatorServer, opts ...grpc.ServerOption) EstimatorClient {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	server := grpc.NewServer(opts...)
	RegisterEstimatorServer(server, implementation)
	t.Cleanup(server.Stop)
	go func() { _ = server.Serve(listener) }()
	conn, err := grpc.NewClient(listener.Addr().String(),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, conn.Close()) })
	return NewEstimatorClient(conn)
}
