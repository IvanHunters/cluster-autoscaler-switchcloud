package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"

	"google.golang.org/grpc"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"

	pb "github.com/IvanHunters/cluster-autoscaler-switchcloud/internal/grpc"
	"github.com/IvanHunters/cluster-autoscaler-switchcloud/internal/provider"
)

func main() {
	var (
		configPath    = flag.String("config", "/etc/switchcloud/config.yaml", "Path to provider config file")
		listenAddr    = flag.String("address", ":8086", "gRPC listen address")
		secretNS      = flag.String("secret-namespace", "kube-system", "Namespace where machine config Secrets live")
	)
	flag.Parse()

	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(log)

	cfg, err := provider.LoadConfig(*configPath)
	if err != nil {
		slog.Error("loading config", "error", err)
		os.Exit(1)
	}

	ctx := context.Background()

	mgr, err := provider.NewManager(ctx, cfg)
	if err != nil {
		slog.Error("initialising manager", "error", err)
		os.Exit(1)
	}

	if err := mgr.Refresh(ctx); err != nil {
		slog.Error("initial refresh", "error", err)
		os.Exit(1)
	}

	k8s, err := newKubeClient()
	if err != nil {
		slog.Error("creating kube client", "error", err)
		os.Exit(1)
	}

	getUserData := func(ctx context.Context, secretName string) ([]byte, error) {
		return getMachineConfig(ctx, k8s, *secretNS, secretName)
	}

	srv := grpc.NewServer()
	pb.RegisterCloudProviderServer(srv, provider.NewGRPCServer(mgr, getUserData))

	lis, err := net.Listen("tcp", *listenAddr)
	if err != nil {
		slog.Error("listening", "address", *listenAddr, "error", err)
		os.Exit(1)
	}

	slog.Info("starting switchcloud autoscaler provider", "address", *listenAddr)
	if err := srv.Serve(lis); err != nil {
		slog.Error("gRPC server error", "error", err)
		os.Exit(1)
	}
}

func newKubeClient() (*kubernetes.Clientset, error) {
	config, err := rest.InClusterConfig()
	if err != nil {
		return nil, fmt.Errorf("in-cluster config: %w", err)
	}
	return kubernetes.NewForConfig(config)
}

// getMachineConfig retrieves the Talos machine config from a Kubernetes Secret.
// The Secret must have a "user-data" key containing the machine config YAML.
func getMachineConfig(ctx context.Context, k8s *kubernetes.Clientset, namespace, secretName string) ([]byte, error) {
	secret, err := k8s.CoreV1().Secrets(namespace).Get(ctx, secretName, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("getting secret %s/%s: %w", namespace, secretName, err)
	}
	data, ok := secret.Data["user-data"]
	if !ok {
		return nil, fmt.Errorf("secret %s/%s has no 'user-data' key", namespace, secretName)
	}
	return data, nil
}
