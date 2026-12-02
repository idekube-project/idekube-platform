// kwok-sim-responder simulates the data-plane endpoints of thousands of KWOK
// virtual nodes and workspace pods using Linux AnyIP local routes:
//  1. Instant mock PVC/PV binder for StorageClass "kwok-sfs" (handles 20k+ PVCs)
//  2. Per-workspace mTLS sidecar API on :7071 (and HTTP fallback on :7070)
//  3. Workspace HTTP echo server on :8888 and :8080 (for Envoy gateway tests)
//  4. Mock kubelet /stats/summary HTTPS API on :10250 (for idekube-agent Usage)
//  5. Self-health & Prometheus metrics on :19090
package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"hash/fnv"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/signal"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/informers"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/cache"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/util/workqueue"
)

type config struct {
	kubeconfig     string
	storageClass   string
	pvcWorkers     int
	sidecarTLSAddr string
	sidecarAddr    string
	workspacePorts string
	kubeletAddr    string
	metricsAddr    string
	opsProxyAddr   string
	agentNamespace string
	kubeQPS        float64
	kubeBurst      int
}

type secretEntry struct {
	cert   tls.Certificate
	caPool *x509.CertPool
}

type stats struct {
	pvcBound         atomic.Int64
	pvcExpanded      atomic.Int64
	pvcDeleted       atomic.Int64
	pvcErrors        atomic.Int64
	sidecarGetRev    atomic.Int64
	sidecarPutCfg    atomic.Int64
	sidecarTLSMisses atomic.Int64
	workspaceReqs    atomic.Int64
	kubeletScrapes   atomic.Int64
}

type responder struct {
	cfg     config
	client  kubernetes.Interface
	log     *slog.Logger
	started time.Time
	stats   stats

	// workspace ID -> *secretEntry (from ws-<id>-tls Secrets)
	secrets sync.Map
	// workspace ID (or pod IP fallback) -> int64 revision
	revisions sync.Map

	// IP -> nodeName
	ipToNode sync.Map
	// pod indexer by spec.nodeName
	podIndexer cache.Indexer
	// pvc cache by namespace/name -> requested bytes
	pvcSizes sync.Map

	pvcQueue workqueue.TypedRateLimitingInterface[string]
}

func main() {
	var cfg config
	flag.StringVar(&cfg.kubeconfig, "kubeconfig", "", "Path to kubeconfig (empty uses KUBECONFIG or in-cluster)")
	flag.StringVar(&cfg.storageClass, "storage-class", "kwok-sfs", "StorageClass name to auto-bind instantaneously")
	flag.IntVar(&cfg.pvcWorkers, "pvc-workers", 64, "Concurrent workers for instant PVC binding")
	flag.StringVar(&cfg.sidecarTLSAddr, "sidecar-tls-addr", ":7071", "Listen address for mTLS sidecar agent API")
	flag.StringVar(&cfg.sidecarAddr, "sidecar-addr", ":7070", "Listen address for HTTP sidecar API")
	flag.StringVar(&cfg.workspacePorts, "workspace-ports", "8888,8080", "Comma-separated workspace HTTP ports to answer")
	flag.StringVar(&cfg.kubeletAddr, "kubelet-addr", ":10255", "Listen address for mock kubelet /stats/summary HTTPS API")
	flag.StringVar(&cfg.metricsAddr, "metrics-addr", ":19090", "Listen address for responder health and metrics")
	flag.StringVar(&cfg.opsProxyAddr, "ops-proxy-addr", ":19091", "Listen address for dynamic agent/Envoy ops scrape proxy")
	flag.StringVar(&cfg.agentNamespace, "agent-namespace", "idekube-worker", "Namespace hosting idekube-agent pods for ops proxy")
	flag.Float64Var(&cfg.kubeQPS, "kube-qps", 600, "Kubernetes client QPS")
	flag.IntVar(&cfg.kubeBurst, "kube-burst", 1200, "Kubernetes client burst")
	flag.Parse()

	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	restCfg, err := loadKubeConfig(cfg.kubeconfig)
	if err != nil {
		log.Error("failed to load kubeconfig", "error", err)
		os.Exit(1)
	}
	restCfg.QPS = float32(cfg.kubeQPS)
	restCfg.Burst = cfg.kubeBurst

	client, err := kubernetes.NewForConfig(restCfg)
	if err != nil {
		log.Error("failed to create kubernetes client", "error", err)
		os.Exit(1)
	}

	r := &responder{
		cfg:     cfg,
		client:  client,
		log:     log,
		started: time.Now(),
		pvcQueue: workqueue.NewTypedRateLimitingQueue(
			workqueue.DefaultTypedControllerRateLimiter[string](),
		),
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if err := r.run(ctx); err != nil && !errors.Is(err, context.Canceled) {
		log.Error("responder exited with error", "error", err)
		os.Exit(1)
	}
}

func loadKubeConfig(path string) (*rest.Config, error) {
	if path != "" {
		return clientcmd.BuildConfigFromFlags("", path)
	}
	if env := os.Getenv("KUBECONFIG"); env != "" {
		return clientcmd.BuildConfigFromFlags("", env)
	}
	if cfg, err := rest.InClusterConfig(); err == nil {
		return cfg, nil
	}
	return clientcmd.NewNonInteractiveDeferredLoadingClientConfig(
		clientcmd.NewDefaultClientConfigLoadingRules(), &clientcmd.ConfigOverrides{},
	).ClientConfig()
}

func stripManagedFields(obj any) (any, error) {
	if accessor, err := meta.Accessor(obj); err == nil {
		accessor.SetManagedFields(nil)
	}
	return obj, nil
}

const byNodeIndex = "byNode"

func (r *responder) run(ctx context.Context) error {
	factory := informers.NewSharedInformerFactoryWithOptions(
		r.client, 0, informers.WithTransform(stripManagedFields),
	)

	nodeInf := factory.Core().V1().Nodes().Informer()
	_, _ = nodeInf.AddEventHandler(cache.ResourceEventHandlerFuncs{
		AddFunc:    r.onNode,
		UpdateFunc: func(_, obj any) { r.onNode(obj) },
		DeleteFunc: r.onNodeDelete,
	})

	podInf := factory.Core().V1().Pods().Informer()
	if err := podInf.AddIndexers(cache.Indexers{
		byNodeIndex: func(obj any) ([]string, error) {
			pod, ok := obj.(*corev1.Pod)
			if !ok || pod.Spec.NodeName == "" {
				return nil, nil
			}
			return []string{pod.Spec.NodeName}, nil
		},
	}); err != nil {
		return err
	}
	r.podIndexer = podInf.GetIndexer()
	_, _ = podInf.AddEventHandler(cache.ResourceEventHandlerFuncs{
		DeleteFunc: r.onPodDelete,
	})

	secretInf := factory.Core().V1().Secrets().Informer()
	_, _ = secretInf.AddEventHandler(cache.ResourceEventHandlerFuncs{
		AddFunc:    r.onSecret,
		UpdateFunc: func(_, obj any) { r.onSecret(obj) },
		DeleteFunc: r.onSecretDelete,
	})

	pvcInf := factory.Core().V1().PersistentVolumeClaims().Informer()
	_, _ = pvcInf.AddEventHandler(cache.ResourceEventHandlerFuncs{
		AddFunc:    r.onPVC,
		UpdateFunc: func(_, obj any) { r.onPVC(obj) },
		DeleteFunc: r.onPVCDelete,
	})

	factory.Start(ctx.Done())
	r.log.Info("waiting for kubernetes informer caches to sync")
	if !cache.WaitForCacheSync(ctx.Done(),
		nodeInf.HasSynced, podInf.HasSynced, secretInf.HasSynced, pvcInf.HasSynced) {
		return errors.New("informer cache sync cancelled")
	}
	r.log.Info("informer caches synced")

	var wg sync.WaitGroup
	for i := 0; i < r.cfg.pvcWorkers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r.pvcWorker(ctx, pvcInf.GetIndexer())
		}()
	}

	var servers []*http.Server

	// 1. mTLS Sidecar API (:7071)
	sidecarMux := r.sidecarMux()
	mtlsSrv := &http.Server{
		Addr:              r.cfg.sidecarTLSAddr,
		Handler:           sidecarMux,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
		TLSConfig: &tls.Config{
			MinVersion:         tls.VersionTLS12,
			GetConfigForClient: r.sidecarTLSConfigForClient,
		},
	}
	servers = append(servers, mtlsSrv)
	wg.Add(1)
	go func() {
		defer wg.Done()
		ln, err := net.Listen("tcp4", r.cfg.sidecarTLSAddr)
		if err != nil {
			r.log.Error("listen sidecar mTLS failed", "addr", r.cfg.sidecarTLSAddr, "error", err)
			return
		}
		r.log.Info("listening sidecar mTLS API", "addr", r.cfg.sidecarTLSAddr)
		tlsLn := tls.NewListener(ln, mtlsSrv.TLSConfig)
		if err := mtlsSrv.Serve(tlsLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
			r.log.Error("sidecar mTLS server stopped", "error", err)
		}
	}()

	// 2. Plain HTTP Sidecar API (:7070)
	httpSidecarSrv := &http.Server{
		Addr:              r.cfg.sidecarAddr,
		Handler:           sidecarMux,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	servers = append(servers, httpSidecarSrv)
	wg.Add(1)
	go func() {
		defer wg.Done()
		r.log.Info("listening sidecar HTTP API", "addr", r.cfg.sidecarAddr)
		if err := httpSidecarSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			r.log.Error("sidecar HTTP server stopped", "error", err)
		}
	}()

	// 3. Workspace HTTP Echo Servers (e.g. :8888, :8080)
	wsHandler := r.workspaceHandler()
	for _, rawPort := range strings.Split(r.cfg.workspacePorts, ",") {
		p := strings.TrimSpace(rawPort)
		if p == "" {
			continue
		}
		addr := ":" + p
		srv := &http.Server{
			Addr:              addr,
			Handler:           wsHandler,
			ReadHeaderTimeout: 5 * time.Second,
			IdleTimeout:       90 * time.Second,
		}
		servers = append(servers, srv)
		wg.Add(1)
		go func(s *http.Server) {
			defer wg.Done()
			r.log.Info("listening workspace echo server", "addr", s.Addr)
			if err := s.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				r.log.Error("workspace echo server stopped", "addr", s.Addr, "error", err)
			}
		}(srv)
	}

	// 4. Mock Kubelet /stats/summary HTTPS API (:10250)
	kubeletCert, err := generateSelfSignedCert()
	if err != nil {
		return fmt.Errorf("generating kubelet self-signed cert: %w", err)
	}
	kubeletMux := http.NewServeMux()
	kubeletMux.HandleFunc("GET /stats/summary", r.handleKubeletSummary)
	kubeletMux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok\n"))
	})
	kubeletSrv := &http.Server{
		Addr:              r.cfg.kubeletAddr,
		Handler:           kubeletMux,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
		TLSConfig: &tls.Config{
			MinVersion:   tls.VersionTLS12,
			Certificates: []tls.Certificate{kubeletCert},
		},
	}
	servers = append(servers, kubeletSrv)
	wg.Add(1)
	go func() {
		defer wg.Done()
		ln, err := net.Listen("tcp4", r.cfg.kubeletAddr)
		if err != nil {
			r.log.Error("listen mock kubelet failed", "addr", r.cfg.kubeletAddr, "error", err)
			return
		}
		r.log.Info("listening mock kubelet summary API", "addr", r.cfg.kubeletAddr)
		tlsLn := tls.NewListener(ln, kubeletSrv.TLSConfig)
		if err := kubeletSrv.Serve(tlsLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
			r.log.Error("mock kubelet server stopped", "error", err)
		}
	}()

	// 5. Self health & Prometheus metrics (:19090)
	metricsMux := http.NewServeMux()
	metricsMux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok\n"))
	})
	metricsMux.HandleFunc("GET /metrics", r.handleMetrics)
	metricsSrv := &http.Server{
		Addr:              r.cfg.metricsAddr,
		Handler:           metricsMux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	servers = append(servers, metricsSrv)
	wg.Add(1)
	go func() {
		defer wg.Done()
		r.log.Info("listening metrics server", "addr", r.cfg.metricsAddr)
		if err := metricsSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			r.log.Error("metrics server stopped", "error", err)
		}
	}()

	// 6. Dynamic Agent (:9091) & Envoy (:9902) Ops Scrape Proxy (:19091)
	if r.cfg.opsProxyAddr != "" {
		opsSrv := &http.Server{
			Addr:              r.cfg.opsProxyAddr,
			Handler:           r.opsProxyHandler(),
			ReadHeaderTimeout: 5 * time.Second,
			IdleTimeout:       60 * time.Second,
		}
		servers = append(servers, opsSrv)
		wg.Add(1)
		go func() {
			defer wg.Done()
			r.log.Info("listening agent/envoy ops proxy", "addr", r.cfg.opsProxyAddr, "namespace", r.cfg.agentNamespace)
			if err := opsSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				r.log.Error("ops proxy server stopped", "error", err)
			}
		}()
	}

	<-ctx.Done()
	r.log.Info("shutting down responder")
	r.pvcQueue.ShutDown()
	shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, s := range servers {
		_ = s.Shutdown(shutCtx)
	}
	wg.Wait()
	return nil
}

// --- Node Informer ---

func (r *responder) onNode(obj any) {
	node, ok := obj.(*corev1.Node)
	if !ok {
		return
	}
	for _, a := range node.Status.Addresses {
		if a.Type == corev1.NodeInternalIP && a.Address != "" {
			r.ipToNode.Store(a.Address, node.Name)
		}
	}
}

func (r *responder) onNodeDelete(obj any) {
	if d, ok := obj.(cache.DeletedFinalStateUnknown); ok {
		obj = d.Obj
	}
	node, ok := obj.(*corev1.Node)
	if !ok {
		return
	}
	for _, a := range node.Status.Addresses {
		if a.Type == corev1.NodeInternalIP && a.Address != "" {
			r.ipToNode.Delete(a.Address)
		}
	}
}

// --- Secret Informer (for mTLS sidecar ws-<id>-tls) ---

func workspaceIDFromSecret(name string) (string, bool) {
	if !strings.HasPrefix(name, "ws-") || !strings.HasSuffix(name, "-tls") {
		return "", false
	}
	id := strings.TrimSuffix(strings.TrimPrefix(name, "ws-"), "-tls")
	return id, id != ""
}

func (r *responder) onSecret(obj any) {
	sec, ok := obj.(*corev1.Secret)
	if !ok {
		return
	}
	id, ok := workspaceIDFromSecret(sec.Name)
	if !ok {
		return
	}
	certPEM, keyPEM, caPEM := sec.Data["tls.crt"], sec.Data["tls.key"], sec.Data["ca.crt"]
	if len(certPEM) == 0 || len(keyPEM) == 0 || len(caPEM) == 0 {
		return
	}
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		return
	}
	r.secrets.Store(id, &secretEntry{cert: cert, caPool: pool})
}

func (r *responder) onSecretDelete(obj any) {
	if d, ok := obj.(cache.DeletedFinalStateUnknown); ok {
		obj = d.Obj
	}
	sec, ok := obj.(*corev1.Secret)
	if !ok {
		return
	}
	if id, ok := workspaceIDFromSecret(sec.Name); ok {
		r.secrets.Delete(id)
		r.revisions.Delete(id)
		r.revisions.Delete("ws-" + id + ".idekube.internal")
	}
}

func (r *responder) onPodDelete(obj any) {
	if d, ok := obj.(cache.DeletedFinalStateUnknown); ok {
		obj = d.Obj
	}
	pod, ok := obj.(*corev1.Pod)
	if !ok {
		return
	}
	if id := pod.Labels["idekube.io/workspace"]; id != "" {
		r.revisions.Delete(id)
		r.revisions.Delete("ws-" + id + ".idekube.internal")
	}
}

func (r *responder) sidecarTLSConfigForClient(hello *tls.ClientHelloInfo) (*tls.Config, error) {
	sni := strings.ToLower(strings.TrimSpace(hello.ServerName))
	if !strings.HasPrefix(sni, "ws-") || !strings.HasSuffix(sni, ".idekube.internal") {
		r.stats.sidecarTLSMisses.Add(1)
		return nil, fmt.Errorf("unexpected sidecar SNI %q", sni)
	}
	id := strings.TrimSuffix(strings.TrimPrefix(sni, "ws-"), ".idekube.internal")
	raw, ok := r.secrets.Load(id)
	if !ok {
		r.stats.sidecarTLSMisses.Add(1)
		return nil, fmt.Errorf("sidecar TLS secret for workspace %q not yet cached", id)
	}
	entry := raw.(*secretEntry)
	return &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{entry.cert},
		ClientAuth:   tls.RequireAndVerifyClientCert,
		ClientCAs:    entry.caPool,
	}, nil
}

// --- Sidecar API (:7071 mTLS / :7070 HTTP) ---

func (r *responder) sidecarMux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("GET /.idekube/healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("GET /agent/v1/revision", func(w http.ResponseWriter, req *http.Request) {
		r.stats.sidecarGetRev.Add(1)
		key := sidecarKey(req)
		var rev int64
		if v, ok := r.revisions.Load(key); ok {
			rev = v.(int64)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]int64{"revision": rev})
	})
	mux.HandleFunc("PUT /agent/v1/config", func(w http.ResponseWriter, req *http.Request) {
		r.stats.sidecarPutCfg.Add(1)
		body, _ := io.ReadAll(io.LimitReader(req.Body, 2<<20))
		rev, err := parseSidecarConfigRevision(body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		key := sidecarKey(req)
		if prev, ok := r.revisions.Load(key); !ok || rev > prev.(int64) {
			r.revisions.Store(key, rev)
		} else {
			rev = prev.(int64)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]int64{"revision": rev})
	})
	return mux
}

func parseSidecarConfigRevision(body []byte) (int64, error) {
	var parsed struct {
		Revision json.RawMessage `json:"revision"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return 0, fmt.Errorf("invalid sidecar config JSON: %w", err)
	}
	raw := bytes.TrimSpace(parsed.Revision)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return 0, errors.New("missing sidecar config revision")
	}
	var rev int64
	if raw[0] == '"' {
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return 0, fmt.Errorf("invalid string revision: %w", err)
		}
		n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
		if err != nil {
			return 0, fmt.Errorf("invalid integer string revision %q: %w", s, err)
		}
		rev = n
	} else {
		if err := json.Unmarshal(raw, &rev); err != nil {
			return 0, fmt.Errorf("invalid numeric revision: %w", err)
		}
	}
	if rev <= 0 {
		return 0, fmt.Errorf("sidecar config revision must be positive, got %d", rev)
	}
	return rev, nil
}

func sidecarKey(req *http.Request) string {
	if req.TLS != nil && req.TLS.ServerName != "" {
		return req.TLS.ServerName
	}
	if req.Host != "" {
		return req.Host
	}
	if addr, ok := req.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr); ok {
		return addr.IP.String()
	}
	return "default"
}

// --- Workspace Echo Server (:8888, :8080) ---

func (r *responder) workspaceHandler() http.Handler {
	// Pre-allocated padding buffer for ?bytes=N so activity-threshold tests do
	// zero allocations under heavy QPS.
	const maxPad = 64 * 1024
	padBuf := make([]byte, maxPad)
	for i := range padBuf {
		padBuf[i] = 'a'
	}
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.stats.workspaceReqs.Add(1)
		localIP := ""
		if addr, ok := req.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr); ok {
			localIP = addr.IP.String()
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-KWOK-Pod-IP", localIP)
		if rawBytes := req.URL.Query().Get("bytes"); rawBytes != "" {
			if n, err := strconv.Atoi(rawBytes); err == nil && n > 0 {
				if n > maxPad {
					n = maxPad
				}
				w.Header().Set("Content-Type", "application/octet-stream")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(padBuf[:n])
				return
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]string{
			"status": "ok",
			"pod_ip": localIP,
			"host":   req.Host,
			"path":   req.URL.Path,
		})
	})
}

// --- Instant Mock PVC Binder (StorageClass kwok-sfs) ---

func (r *responder) matchesStorageClass(pvc *corev1.PersistentVolumeClaim) bool {
	if pvc == nil || pvc.Spec.StorageClassName == nil {
		return false
	}
	return *pvc.Spec.StorageClassName == r.cfg.storageClass
}

func (r *responder) onPVC(obj any) {
	pvc, ok := obj.(*corev1.PersistentVolumeClaim)
	if !ok {
		return
	}
	if q, ok := pvc.Spec.Resources.Requests[corev1.ResourceStorage]; ok {
		r.pvcSizes.Store(pvc.Namespace+"/"+pvc.Name, uint64(q.Value()))
	}
	if !r.matchesStorageClass(pvc) || pvc.DeletionTimestamp != nil {
		return
	}
	needsBind := pvc.Status.Phase != corev1.ClaimBound || pvc.Spec.VolumeName == ""
	needsResize := false
	if pvc.Status.Phase == corev1.ClaimBound {
		reqQ := pvc.Spec.Resources.Requests[corev1.ResourceStorage]
		capQ := pvc.Status.Capacity[corev1.ResourceStorage]
		if reqQ.Cmp(capQ) > 0 {
			needsResize = true
		}
	}
	if needsBind || needsResize {
		if key, err := cache.MetaNamespaceKeyFunc(pvc); err == nil {
			r.pvcQueue.Add(key)
		}
	}
}

func (r *responder) onPVCDelete(obj any) {
	if d, ok := obj.(cache.DeletedFinalStateUnknown); ok {
		obj = d.Obj
	}
	pvc, ok := obj.(*corev1.PersistentVolumeClaim)
	if !ok {
		return
	}
	r.pvcSizes.Delete(pvc.Namespace + "/" + pvc.Name)
	if !r.matchesStorageClass(pvc) {
		return
	}
	pvName := "kwok-pv-" + string(pvc.UID)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := r.client.CoreV1().PersistentVolumes().Delete(ctx, pvName, metav1.DeleteOptions{})
		if err == nil {
			r.stats.pvcDeleted.Add(1)
		} else if !apierrors.IsNotFound(err) {
			r.log.Warn("deleting mock PV failed", "pv", pvName, "error", err)
		}
	}()
}

func (r *responder) pvcWorker(ctx context.Context, indexer cache.Indexer) {
	for {
		key, shutdown := r.pvcQueue.Get()
		if shutdown {
			return
		}
		func() {
			defer r.pvcQueue.Done(key)
			if err := r.syncPVC(ctx, indexer, key); err != nil {
				r.stats.pvcErrors.Add(1)
				if r.pvcQueue.NumRequeues(key) < 10 {
					r.pvcQueue.AddRateLimited(key)
				} else {
					r.log.Warn("giving up syncing mock PVC", "pvc", key, "error", err)
					r.pvcQueue.Forget(key)
				}
				return
			}
			r.pvcQueue.Forget(key)
		}()
	}
}

func (r *responder) syncPVC(ctx context.Context, indexer cache.Indexer, key string) error {
	obj, exists, err := indexer.GetByKey(key)
	if err != nil || !exists {
		return err
	}
	pvc := obj.(*corev1.PersistentVolumeClaim).DeepCopy()
	if pvc.DeletionTimestamp != nil || !r.matchesStorageClass(pvc) {
		return nil
	}
	reqQty, ok := pvc.Spec.Resources.Requests[corev1.ResourceStorage]
	if !ok || reqQty.IsZero() {
		reqQty = resource.MustParse("10Gi")
	}
	modes := pvc.Spec.AccessModes
	if len(modes) == 0 {
		modes = []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce}
	}

	// Fast resize path for already-bound PVC
	if pvc.Status.Phase == corev1.ClaimBound && pvc.Spec.VolumeName != "" {
		capQty := pvc.Status.Capacity[corev1.ResourceStorage]
		if reqQty.Cmp(capQty) <= 0 {
			return nil
		}
		patch := fmt.Sprintf(`{"status":{"capacity":{"storage":%q}}}`, reqQty.String())
		if _, err := r.client.CoreV1().PersistentVolumeClaims(pvc.Namespace).Patch(
			ctx, pvc.Name, types.MergePatchType, []byte(patch), metav1.PatchOptions{}, "status",
		); err != nil {
			return ignoreNotFound(err)
		}
		r.stats.pvcExpanded.Add(1)
		return nil
	}

	pvName := "kwok-pv-" + string(pvc.UID)
	sc := r.cfg.storageClass
	pv := &corev1.PersistentVolume{
		ObjectMeta: metav1.ObjectMeta{
			Name: pvName,
			Annotations: map[string]string{
				"pv.kubernetes.io/bound-by-controller": "yes",
				"kwok.x-k8s.io/mock-volume":            "true",
			},
			Labels: map[string]string{
				"kwok.x-k8s.io/mock-volume": "true",
			},
		},
		Spec: corev1.PersistentVolumeSpec{
			Capacity:                      corev1.ResourceList{corev1.ResourceStorage: reqQty},
			AccessModes:                   modes,
			PersistentVolumeReclaimPolicy: corev1.PersistentVolumeReclaimDelete,
			StorageClassName:              sc,
			ClaimRef: &corev1.ObjectReference{
				Kind:       "PersistentVolumeClaim",
				APIVersion: "v1",
				Namespace:  pvc.Namespace,
				Name:       pvc.Name,
				UID:        pvc.UID,
			},
			PersistentVolumeSource: corev1.PersistentVolumeSource{
				HostPath: &corev1.HostPathVolumeSource{
					Path: fmt.Sprintf("/tmp/kwok-sfs/%s/%s", pvc.Namespace, pvc.Name),
				},
			},
		},
	}
	if _, err := r.client.CoreV1().PersistentVolumes().Create(ctx, pv, metav1.CreateOptions{}); err != nil && !apierrors.IsAlreadyExists(err) {
		return err
	}
	if _, err := r.client.CoreV1().PersistentVolumes().Patch(
		ctx, pvName, types.MergePatchType, []byte(`{"status":{"phase":"Bound"}}`), metav1.PatchOptions{}, "status",
	); err != nil && !apierrors.IsNotFound(err) {
		return err
	}

	specPatch, _ := json.Marshal(map[string]any{
		"metadata": map[string]any{
			"annotations": map[string]string{
				"pv.kubernetes.io/bind-completed":      "yes",
				"pv.kubernetes.io/bound-by-controller": "yes",
			},
		},
		"spec": map[string]any{
			"volumeName": pvName,
		},
	})
	if _, err := r.client.CoreV1().PersistentVolumeClaims(pvc.Namespace).Patch(
		ctx, pvc.Name, types.MergePatchType, specPatch, metav1.PatchOptions{},
	); err != nil {
		return ignoreNotFound(err)
	}

	statusPatch, _ := json.Marshal(map[string]any{
		"status": map[string]any{
			"phase":       corev1.ClaimBound,
			"accessModes": modes,
			"capacity": map[string]string{
				"storage": reqQty.String(),
			},
		},
	})
	if _, err := r.client.CoreV1().PersistentVolumeClaims(pvc.Namespace).Patch(
		ctx, pvc.Name, types.MergePatchType, statusPatch, metav1.PatchOptions{}, "status",
	); err != nil {
		return ignoreNotFound(err)
	}
	r.stats.pvcBound.Add(1)
	return nil
}

func ignoreNotFound(err error) error {
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}

// --- Mock Kubelet /stats/summary HTTPS API (:10250) ---

type kubeletSummary struct {
	Node kubeletNodeStats  `json:"node"`
	Pods []kubeletPodStats `json:"pods"`
}

type kubeletNodeStats struct {
	NodeName string              `json:"nodeName"`
	CPU      *kubeletCPUStats    `json:"cpu"`
	Memory   *kubeletMemoryStats `json:"memory"`
	Fs       *kubeletFsStats     `json:"fs"`
}

type kubeletCPUStats struct {
	UsageNanoCores uint64 `json:"usageNanoCores"`
}

type kubeletMemoryStats struct {
	WorkingSetBytes uint64 `json:"workingSetBytes"`
}

type kubeletFsStats struct {
	UsedBytes     uint64 `json:"usedBytes"`
	CapacityBytes uint64 `json:"capacityBytes"`
}

type kubeletPodStats struct {
	PodRef  kubeletPodRef       `json:"podRef"`
	CPU     *kubeletCPUStats    `json:"cpu"`
	Memory  *kubeletMemoryStats `json:"memory"`
	Network *kubeletNetStats    `json:"network"`
	Volume  []kubeletVolStats   `json:"volume,omitempty"`
}

type kubeletPodRef struct {
	Name      string    `json:"name"`
	Namespace string    `json:"namespace"`
	UID       types.UID `json:"uid"`
}

type kubeletNetStats struct {
	RxBytes uint64 `json:"rxBytes"`
	TxBytes uint64 `json:"txBytes"`
}

type kubeletVolStats struct {
	UsedBytes     uint64         `json:"usedBytes"`
	CapacityBytes uint64         `json:"capacityBytes"`
	PVCRef        *kubeletPVCRef `json:"pvcRef,omitempty"`
}

type kubeletPVCRef struct {
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
}

func (r *responder) handleKubeletSummary(w http.ResponseWriter, req *http.Request) {
	r.stats.kubeletScrapes.Add(1)
	localIP := ""
	if addr, ok := req.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr); ok {
		localIP = addr.IP.String()
	}
	nodeName := ""
	if v, ok := r.ipToNode.Load(localIP); ok {
		nodeName = v.(string)
	}
	if q := req.URL.Query().Get("node"); q != "" {
		nodeName = q
	}

	elapsed := uint64(max(int64(time.Since(r.started).Seconds()), 1))
	var objs []any
	if nodeName != "" && r.podIndexer != nil {
		objs, _ = r.podIndexer.ByIndex(byNodeIndex, nodeName)
	}

	pods := make([]kubeletPodStats, 0, len(objs))
	var nodeCPUNano, nodeMemBytes uint64
	for _, o := range objs {
		pod, ok := o.(*corev1.Pod)
		if !ok || pod.Status.Phase != corev1.PodRunning || pod.DeletionTimestamp != nil {
			continue
		}
		cpuNano, memBytes, rxRate, txRate := synthPodMetrics(string(pod.UID))
		nodeCPUNano += cpuNano
		nodeMemBytes += memBytes

		var vols []kubeletVolStats
		for _, v := range pod.Spec.Volumes {
			if v.PersistentVolumeClaim == nil {
				continue
			}
			claim := v.PersistentVolumeClaim.ClaimName
			capBytes := uint64(40) << 30 // 40 GiB default
			if raw, ok := r.pvcSizes.Load(pod.Namespace + "/" + claim); ok && raw.(uint64) > 0 {
				capBytes = raw.(uint64)
			}
			// Realistic ~2.1% actual used (matching production SFS Turbo survey).
			usedBytes := max(capBytes/48, uint64(64)<<20)
			vols = append(vols, kubeletVolStats{
				UsedBytes:     usedBytes,
				CapacityBytes: capBytes,
				PVCRef:        &kubeletPVCRef{Name: claim, Namespace: pod.Namespace},
			})
		}

		pods = append(pods, kubeletPodStats{
			PodRef: kubeletPodRef{
				Name:      pod.Name,
				Namespace: pod.Namespace,
				UID:       pod.UID,
			},
			CPU:    &kubeletCPUStats{UsageNanoCores: cpuNano},
			Memory: &kubeletMemoryStats{WorkingSetBytes: memBytes},
			Network: &kubeletNetStats{
				RxBytes: elapsed * rxRate,
				TxBytes: elapsed * txRate,
			},
			Volume: vols,
		})
	}

	// Base system overhead so node stats are never zero.
	nodeCPUNano += 250_000_000    // 250m
	nodeMemBytes += 2 * (1 << 30) // 2 GiB
	resp := kubeletSummary{
		Node: kubeletNodeStats{
			NodeName: nodeName,
			CPU:      &kubeletCPUStats{UsageNanoCores: nodeCPUNano},
			Memory:   &kubeletMemoryStats{WorkingSetBytes: nodeMemBytes},
			Fs: &kubeletFsStats{
				UsedBytes:     80 * (1 << 30),
				CapacityBytes: 1000 * (1 << 30),
			},
		},
		Pods: pods,
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

// synthPodMetrics distributes pods across 4 realistic activity tiers:
//   - 5%  interactive_high  (150-450m CPU, 1.2-2.4 GiB RAM, 250 KiB/s net)
//   - 25% moderate          (35-90m CPU,   600-1000 MiB RAM, 40 KiB/s net)
//   - 40% background_agent  (12-22m CPU,   450-650 MiB RAM, 10 KiB/s net)
//   - 30% pure_idle         (2-8m CPU,     300-500 MiB RAM, 200 B/s net)
func synthPodMetrics(uid string) (cpuNano, memBytes, rxPerSec, txPerSec uint64) {
	h := fnv.New64a()
	_, _ = h.Write([]byte(uid))
	v := h.Sum64()
	bucket := v % 100
	jitter := (v >> 8) % 100
	switch {
	case bucket < 5:
		cpuNano = (150 + jitter*3) * 1_000_000
		memBytes = (1200 + jitter*12) << 20
		rxPerSec, txPerSec = 180*1024, 260*1024
	case bucket < 30:
		cpuNano = (35 + jitter/2) * 1_000_000
		memBytes = (600 + jitter*4) << 20
		rxPerSec, txPerSec = 25*1024, 45*1024
	case bucket < 70:
		cpuNano = (12 + jitter/10) * 1_000_000
		memBytes = (450 + jitter*2) << 20
		rxPerSec, txPerSec = 6*1024, 14*1024
	default:
		cpuNano = (2 + jitter/16) * 1_000_000
		memBytes = (300 + jitter*2) << 20
		rxPerSec, txPerSec = 100, 150
	}
	return
}

func (r *responder) handleMetrics(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	var cachedSecrets, cachedRevisions, cachedNodes int
	r.secrets.Range(func(_, _ any) bool { cachedSecrets++; return true })
	r.revisions.Range(func(_, _ any) bool { cachedRevisions++; return true })
	r.ipToNode.Range(func(_, _ any) bool { cachedNodes++; return true })

	fmt.Fprintf(w, "# TYPE kwok_sim_pvc_bound_total counter\nkwok_sim_pvc_bound_total %d\n", r.stats.pvcBound.Load())
	fmt.Fprintf(w, "# TYPE kwok_sim_pvc_expanded_total counter\nkwok_sim_pvc_expanded_total %d\n", r.stats.pvcExpanded.Load())
	fmt.Fprintf(w, "# TYPE kwok_sim_pvc_deleted_total counter\nkwok_sim_pvc_deleted_total %d\n", r.stats.pvcDeleted.Load())
	fmt.Fprintf(w, "# TYPE kwok_sim_pvc_errors_total counter\nkwok_sim_pvc_errors_total %d\n", r.stats.pvcErrors.Load())
	fmt.Fprintf(w, "# TYPE kwok_sim_sidecar_get_revision_total counter\nkwok_sim_sidecar_get_revision_total %d\n", r.stats.sidecarGetRev.Load())
	fmt.Fprintf(w, "# TYPE kwok_sim_sidecar_put_config_total counter\nkwok_sim_sidecar_put_config_total %d\n", r.stats.sidecarPutCfg.Load())
	fmt.Fprintf(w, "# TYPE kwok_sim_sidecar_tls_misses_total counter\nkwok_sim_sidecar_tls_misses_total %d\n", r.stats.sidecarTLSMisses.Load())
	fmt.Fprintf(w, "# TYPE kwok_sim_workspace_requests_total counter\nkwok_sim_workspace_requests_total %d\n", r.stats.workspaceReqs.Load())
	fmt.Fprintf(w, "# TYPE kwok_sim_kubelet_scrapes_total counter\nkwok_sim_kubelet_scrapes_total %d\n", r.stats.kubeletScrapes.Load())
	fmt.Fprintf(w, "# TYPE kwok_sim_cached_secrets gauge\nkwok_sim_cached_secrets %d\n", cachedSecrets)
	fmt.Fprintf(w, "# TYPE kwok_sim_cached_revisions gauge\nkwok_sim_cached_revisions %d\n", cachedRevisions)
	fmt.Fprintf(w, "# TYPE kwok_sim_cached_nodes gauge\nkwok_sim_cached_nodes %d\n", cachedNodes)
}

func (r *responder) agentPods() []*corev1.Pod {
	if r.podIndexer == nil {
		return nil
	}
	var out []*corev1.Pod
	for _, obj := range r.podIndexer.List() {
		pod, ok := obj.(*corev1.Pod)
		if !ok || pod.Namespace != r.cfg.agentNamespace || pod.DeletionTimestamp != nil || pod.Status.PodIP == "" {
			continue
		}
		if pod.Labels["app.kubernetes.io/name"] != "idekube-worker" {
			continue
		}
		if comp := pod.Labels["app.kubernetes.io/component"]; comp != "" && comp != "agent" {
			continue
		}
		out = append(out, pod)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// opsProxyHandler dynamically routes /agent/<slot>/<path> -> pod[slot]:9091/<path>
// and /envoy/<slot>/<path> -> pod[slot]:9902/<path> so off-cluster Prometheus on
// ik-obs scrapes every individual replica cleanly even across chaos pod kills.
func (r *responder) opsProxyHandler() http.Handler {
	transport := &http.Transport{
		DialContext:           (&net.Dialer{Timeout: 3 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		MaxIdleConns:          64,
		IdleConnTimeout:       30 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
	}
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/agents.json" {
			pods := r.agentPods()
			type info struct {
				Slot  int    `json:"slot"`
				Name  string `json:"name"`
				IP    string `json:"ip"`
				Phase string `json:"phase"`
			}
			out := make([]info, 0, len(pods))
			for i, p := range pods {
				out = append(out, info{Slot: i, Name: p.Name, IP: p.Status.PodIP, Phase: string(p.Status.Phase)})
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(out)
			return
		}
		parts := strings.SplitN(strings.TrimPrefix(req.URL.Path, "/"), "/", 3)
		if len(parts) < 3 {
			http.Error(w, "usage: /agent/<slot>/<path> or /envoy/<slot>/<path>", http.StatusNotFound)
			return
		}
		kind, slotStr, rest := parts[0], parts[1], "/"+parts[2]
		var targetPort int
		switch kind {
		case "agent":
			targetPort = 9091
		case "envoy":
			targetPort = 9902
		default:
			http.Error(w, "unknown ops proxy target", http.StatusNotFound)
			return
		}
		slot, err := strconv.Atoi(slotStr)
		if err != nil || slot < 0 {
			http.Error(w, "invalid slot index", http.StatusBadRequest)
			return
		}
		pods := r.agentPods()
		if slot >= len(pods) {
			http.Error(w, fmt.Sprintf("agent slot %d unavailable (have %d pods)", slot, len(pods)), http.StatusServiceUnavailable)
			return
		}
		pod := pods[slot]
		target := &url.URL{
			Scheme: "http",
			Host:   net.JoinHostPort(pod.Status.PodIP, strconv.Itoa(targetPort)),
		}
		proxy := httputil.NewSingleHostReverseProxy(target)
		proxy.Transport = transport
		proxy.Director = func(outReq *http.Request) {
			outReq.URL.Scheme = target.Scheme
			outReq.URL.Host = target.Host
			outReq.URL.Path = rest
			outReq.URL.RawPath = ""
			outReq.URL.RawQuery = req.URL.RawQuery
			outReq.Host = target.Host
		}
		proxy.ErrorHandler = func(rw http.ResponseWriter, _ *http.Request, perr error) {
			http.Error(rw, fmt.Sprintf("ops proxy to %s (%s:%d): %v", pod.Name, pod.Status.PodIP, targetPort, perr), http.StatusBadGateway)
		}
		proxy.ServeHTTP(w, req)
	})
}

func generateSelfSignedCert() (tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	var serialBytes [8]byte
	_, _ = rand.Read(serialBytes[:])
	serial := new(big.Int).SetUint64(binary.BigEndian.Uint64(serialBytes[:]) | 1)

	ips := []net.IP{net.ParseIP("127.0.0.1")}
	for i := 1; i <= 254; i++ {
		ips = append(ips, net.IPv4(10, 245, 0, byte(i)))
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "kwok-kubelet-mock"},
		NotBefore:    time.Now().Add(-1 * time.Hour),
		NotAfter:     time.Now().Add(365 * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{"localhost", "kwok-kubelet-mock"},
		IPAddresses:  ips,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{
		Certificate: [][]byte{der},
		PrivateKey:  key,
	}, nil
}
