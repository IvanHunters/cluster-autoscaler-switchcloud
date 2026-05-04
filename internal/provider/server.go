package provider

import (
	"context"
	"fmt"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/anypb"

	pb "github.com/IvanHunters/cluster-autoscaler-switchcloud/internal/grpc"
)

// GRPCServer implements the CloudProvider gRPC service defined by the
// cluster-autoscaler external cloud provider protocol.
type GRPCServer struct {
	pb.UnimplementedCloudProviderServer
	mgr        *Manager
	getUserData func(ctx context.Context, secretName string) ([]byte, error)
}

// NewGRPCServer creates a GRPCServer. getUserData is called on scale-up to
// retrieve the Talos machine config from a Kubernetes Secret.
func NewGRPCServer(mgr *Manager, getUserData func(ctx context.Context, secretName string) ([]byte, error)) *GRPCServer {
	return &GRPCServer{mgr: mgr, getUserData: getUserData}
}

// NodeGroups returns all node groups configured for this cloud provider.
func (s *GRPCServer) NodeGroups(_ context.Context, _ *pb.NodeGroupsRequest) (*pb.NodeGroupsResponse, error) {
	groups := s.mgr.NodeGroups()
	resp := &pb.NodeGroupsResponse{
		NodeGroups: make([]*pb.NodeGroup, len(groups)),
	}
	for i, ng := range groups {
		resp.NodeGroups[i] = &pb.NodeGroup{
			Id:      ng.ID(),
			MinSize: int32(ng.MinSize()),
			MaxSize: int32(ng.MaxSize()),
		}
	}
	return resp, nil
}

// NodeGroupForNode returns the node group that owns the given node.
func (s *GRPCServer) NodeGroupForNode(_ context.Context, req *pb.NodeGroupForNodeRequest) (*pb.NodeGroupForNodeResponse, error) {
	if req.Node == nil {
		return nil, status.Error(codes.InvalidArgument, "node is required")
	}
	pid := req.Node.ProviderID
	ng := s.mgr.NodeGroupForNode(pid)
	if ng == nil {
		return &pb.NodeGroupForNodeResponse{}, nil
	}
	return &pb.NodeGroupForNodeResponse{
		NodeGroup: &pb.NodeGroup{
			Id:      ng.ID(),
			MinSize: int32(ng.MinSize()),
			MaxSize: int32(ng.MaxSize()),
		},
	}, nil
}

// NodeGroupTargetSize returns the current number of nodes in a node group.
func (s *GRPCServer) NodeGroupTargetSize(_ context.Context, req *pb.NodeGroupTargetSizeRequest) (*pb.NodeGroupTargetSizeResponse, error) {
	ng, err := s.findGroup(req.Id)
	if err != nil {
		return nil, err
	}
	return &pb.NodeGroupTargetSizeResponse{TargetSize: int32(ng.TargetSize())}, nil
}

// NodeGroupIncreaseSize scales up a node group by delta nodes.
func (s *GRPCServer) NodeGroupIncreaseSize(ctx context.Context, req *pb.NodeGroupIncreaseSizeRequest) (*pb.NodeGroupIncreaseSizeResponse, error) {
	ng, err := s.findGroup(req.Id)
	if err != nil {
		return nil, err
	}

	userData, err := s.getUserData(ctx, ng.cfg.MachineConfigSecret)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "getting user-data for %s: %v", req.Id, err)
	}

	if err := ng.IncreaseSize(ctx, int(req.Delta), userData); err != nil {
		return nil, status.Errorf(codes.Internal, "increasing size of %s: %v", req.Id, err)
	}
	return &pb.NodeGroupIncreaseSizeResponse{}, nil
}

// NodeGroupDeleteNodes deletes specific nodes from a node group.
func (s *GRPCServer) NodeGroupDeleteNodes(ctx context.Context, req *pb.NodeGroupDeleteNodesRequest) (*pb.NodeGroupDeleteNodesResponse, error) {
	ng, err := s.findGroup(req.Id)
	if err != nil {
		return nil, err
	}

	for _, node := range req.Nodes {
		if err := ng.DeleteNode(ctx, node.ProviderID); err != nil {
			return nil, status.Errorf(codes.Internal, "deleting node %s from %s: %v", node.ProviderID, req.Id, err)
		}
	}
	return &pb.NodeGroupDeleteNodesResponse{}, nil
}

// NodeGroupDecreaseTargetSize is a no-op since we track actual running servers,
// not a separate desired count.
func (s *GRPCServer) NodeGroupDecreaseTargetSize(_ context.Context, req *pb.NodeGroupDecreaseTargetSizeRequest) (*pb.NodeGroupDecreaseTargetSizeResponse, error) {
	_, err := s.findGroup(req.Id)
	if err != nil {
		return nil, err
	}
	return &pb.NodeGroupDecreaseTargetSizeResponse{}, nil
}

// NodeGroupNodes returns the provider IDs of all nodes in a node group.
func (s *GRPCServer) NodeGroupNodes(_ context.Context, req *pb.NodeGroupNodesRequest) (*pb.NodeGroupNodesResponse, error) {
	ng, err := s.findGroup(req.Id)
	if err != nil {
		return nil, err
	}
	ids := ng.Nodes()
	instances := make([]*pb.Instance, len(ids))
	for i, id := range ids {
		instances[i] = &pb.Instance{Id: id}
	}
	return &pb.NodeGroupNodesResponse{Instances: instances}, nil
}

// NodeGroupTemplateNodeInfo is not implemented — CA falls back to generic template.
func (s *GRPCServer) NodeGroupTemplateNodeInfo(_ context.Context, _ *pb.NodeGroupTemplateNodeInfoRequest) (*pb.NodeGroupTemplateNodeInfoResponse, error) {
	return nil, status.Error(codes.Unimplemented, "TemplateNodeInfo not implemented")
}

// NodeGroupGetOptions is not implemented — CA uses default options.
func (s *GRPCServer) NodeGroupGetOptions(_ context.Context, _ *pb.NodeGroupAutoscalingOptionsRequest) (*pb.NodeGroupAutoscalingOptionsResponse, error) {
	return nil, status.Error(codes.Unimplemented, "GetOptions not implemented")
}

// Refresh triggers a refresh of node group state from OpenStack.
func (s *GRPCServer) Refresh(ctx context.Context, _ *pb.RefreshRequest) (*pb.RefreshResponse, error) {
	if err := s.mgr.Refresh(ctx); err != nil {
		return nil, status.Errorf(codes.Internal, "refresh: %v", err)
	}
	return &pb.RefreshResponse{}, nil
}

// Cleanup is a no-op — no persistent resources to release.
func (s *GRPCServer) Cleanup(_ context.Context, _ *pb.CleanupRequest) (*pb.CleanupResponse, error) {
	return &pb.CleanupResponse{}, nil
}

// GPULabel returns empty — Switch Cloud node groups do not expose GPU labels.
func (s *GRPCServer) GPULabel(_ context.Context, _ *pb.GPULabelRequest) (*pb.GPULabelResponse, error) {
	return &pb.GPULabelResponse{Label: ""}, nil
}

// GetAvailableGPUTypes returns empty — no GPU configuration for autoscaler.
func (s *GRPCServer) GetAvailableGPUTypes(_ context.Context, _ *pb.GetAvailableGPUTypesRequest) (*pb.GetAvailableGPUTypesResponse, error) {
	return &pb.GetAvailableGPUTypesResponse{GpuTypes: map[string]*anypb.Any{}}, nil
}

// PricingNodePrice is not implemented.
func (s *GRPCServer) PricingNodePrice(_ context.Context, _ *pb.PricingNodePriceRequest) (*pb.PricingNodePriceResponse, error) {
	return nil, status.Error(codes.Unimplemented, "PricingNodePrice not implemented")
}

// PricingPodPrice is not implemented.
func (s *GRPCServer) PricingPodPrice(_ context.Context, _ *pb.PricingPodPriceRequest) (*pb.PricingPodPriceResponse, error) {
	return nil, status.Error(codes.Unimplemented, "PricingPodPrice not implemented")
}

func (s *GRPCServer) findGroup(id string) (*NodeGroup, error) {
	for _, ng := range s.mgr.NodeGroups() {
		if ng.ID() == id {
			return ng, nil
		}
	}
	return nil, status.Errorf(codes.NotFound, "node group %q not found", fmt.Sprintf(id))
}
