package kubernetes

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/idekube-project/idekube-platform/backend/worker"
)

// secret reads a workspace's sidecar TLS Secret from the informer cache when
// running, or directly from the API server otherwise; nil when absent.
func (d *Driver) secret(ctx context.Context, id string) (*corev1.Secret, error) {
	name := SidecarTLSSecretName(id)
	var secret *corev1.Secret
	var err error
	if v := d.views.Load(); v != nil && v.secrets != nil {
		secret, err = v.secrets.Secrets(d.namespace).Get(name)
	} else {
		secret, err = d.client.CoreV1().Secrets(d.namespace).Get(ctx, name, metav1.GetOptions{})
	}
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	return secret, err
}

// secretCurrent reports whether an existing ws-<id>-tls Secret already holds
// the expected worker CA bundle and a valid, non-expiring server certificate
// matching SidecarServerName(workspaceID). Checking this avoids rewriting the
// Secret on every pending reconcile tick while still forcing an immediate
// update on CA rotation or approaching certificate expiry.
func secretCurrent(secret *corev1.Secret, workspaceID, wantCABundle string, now time.Time, renewBefore time.Duration) bool {
	if secret == nil || wantCABundle == "" {
		return false
	}
	if !bytes.Equal(secret.Data["ca.crt"], []byte(wantCABundle)) {
		return false
	}
	certPEM, keyPEM := secret.Data["tls.crt"], secret.Data["tls.key"]
	if len(certPEM) == 0 || len(keyPEM) == 0 {
		return false
	}
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil || len(pair.Certificate) == 0 {
		return false
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return false
	}
	if leaf.NotAfter.Sub(now) <= renewBefore {
		return false
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM([]byte(wantCABundle)) {
		return false
	}
	_, err = leaf.Verify(x509.VerifyOptions{
		Roots:       roots,
		DNSName:     worker.SidecarServerName(workspaceID),
		CurrentTime: now,
		KeyUsages:   []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	})
	return err == nil
}

func hasStatefulSetOwnerRef(secret *corev1.Secret, set *appsv1.StatefulSet) bool {
	if secret == nil || set == nil || len(secret.OwnerReferences) != 1 {
		return false
	}
	ref := secret.OwnerReferences[0]
	return ref.Kind == "StatefulSet" && ref.Name == set.Name && ref.UID == set.UID
}

// StaleSidecarTLS returns the IDs of running mTLS workspaces whose ws-<id>-tls
// Secret is missing, holds a different CA bundle than wantCABundle, or whose
// server certificate expires within renewBefore.
func (d *Driver) StaleSidecarTLS(wantCABundle string, now time.Time, renewBefore time.Duration) ([]string, error) {
	if wantCABundle == "" {
		return nil, nil
	}
	v := d.views.Load()
	if v == nil || v.secrets == nil {
		return nil, nil
	}
	targets, err := d.Sidecars()
	if err != nil {
		return nil, err
	}
	var stale []string
	for _, target := range targets {
		if !target.MTLS {
			continue
		}
		sec, err := v.secrets.Secrets(d.namespace).Get(SidecarTLSSecretName(target.Workspace))
		if err != nil && !apierrors.IsNotFound(err) {
			return nil, err
		}
		if apierrors.IsNotFound(err) || !secretCurrent(sec, target.Workspace, wantCABundle, now, renewBefore) {
			stale = append(stale, target.Workspace)
		}
	}
	return stale, nil
}
