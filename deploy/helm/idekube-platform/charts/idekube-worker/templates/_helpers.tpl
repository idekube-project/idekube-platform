{{- define "worker.fullname" -}}
{{- printf "%s-agent" (.Release.Name | trunc 40 | trimSuffix "-") -}}
{{- end -}}

{{- define "worker.labels" -}}
app.kubernetes.io/name: idekube-worker
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" }}
{{- end -}}

{{- define "worker.selector" -}}
app.kubernetes.io/name: idekube-worker
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/component: agent
{{- end -}}

{{/* Workspaces run apart from the agent, so that what the agent may do
there never reaches the release's own objects. */}}
{{- define "worker.namespace" -}}
{{- .Values.workspaces.namespace | default (printf "%s-workspaces" .Release.Name) -}}
{{- end -}}

{{/* The control plane of the same release, when bundled, or the given one. */}}
{{- define "worker.controlPlane" -}}
{{- if .Values.bundled -}}
{{- if dig "controlPlaneTLS" "enabled" true .Values.global -}}
{{- printf "https://%s-apiserver-tls.%s.svc.cluster.local:8443" (.Release.Name | trunc 40 | trimSuffix "-") .Release.Namespace -}}
{{- else -}}
{{- printf "http://%s-apiserver.%s.svc.cluster.local:8080" (.Release.Name | trunc 40 | trimSuffix "-") .Release.Namespace -}}
{{- end -}}
{{- else -}}
{{- required "set controlPlane.url" .Values.controlPlane.url -}}
{{- end -}}
{{- end -}}

{{/* Secret and key holding the token. */}}
{{- define "worker.tokenSecret" -}}
{{- if .Values.bundled -}}
{{- .Values.existingSecret | default (dig "existingSecret" "" (.Values.global | default dict)) | default (.Release.Name | trunc 40 | trimSuffix "-") -}}
{{- else -}}
{{- .Values.existingSecret | default (include "worker.fullname" .) -}}
{{- end -}}
{{- end -}}

{{- define "worker.tokenKey" -}}
{{- ternary "worker-token" "token" .Values.bundled -}}
{{- end -}}

{{/* Proxies in front of the gateway: the ingress controller, unless set. */}}
{{- define "worker.trustedHops" -}}
{{- if eq (toString .Values.gateway.trustedHops) "" -}}
{{- ternary 1 0 .Values.gateway.ingress.enabled -}}
{{- else -}}
{{- .Values.gateway.trustedHops -}}
{{- end -}}
{{- end -}}

{{/* Port where the agent serves /metrics and /standing. */}}
{{- define "worker.metricsPort" -}}
{{- .Values.agent.metricsPort | default 8081 -}}
{{- end -}}
