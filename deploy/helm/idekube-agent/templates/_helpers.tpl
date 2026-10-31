{{- define "idekube-agent.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{/* Room for the -agent suffix within a 63-character name. */}}
{{- define "idekube-agent.fullname" -}}
{{- default .Release.Name .Values.fullnameOverride | trunc 57 | trimSuffix "-" -}}
{{- end -}}

{{- define "idekube-agent.selectorLabels" -}}
app.kubernetes.io/name: {{ include "idekube-agent.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/component: agent
{{- end -}}

{{- define "idekube-agent.labels" -}}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{ include "idekube-agent.selectorLabels" . }}
app.kubernetes.io/version: {{ include "idekube-agent.imageTag" . | quote }}
app.kubernetes.io/part-of: idekube
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end -}}

{{- define "idekube-agent.imageTag" -}}
{{- $tag := default .Chart.AppVersion .Values.image.tag -}}
{{- if or (not $tag) (eq $tag "latest") -}}
{{- fail "image.tag must name a pinned image tag, not latest" -}}
{{- end -}}
{{- $tag -}}
{{- end -}}

{{- define "idekube-agent.serviceAccountName" -}}
{{- if .Values.serviceAccount.create -}}
{{- default (printf "%s-agent" (include "idekube-agent.fullname" .)) .Values.serviceAccount.name -}}
{{- else -}}
{{- required "serviceAccount.name is required when serviceAccount.create is false" .Values.serviceAccount.name -}}
{{- end -}}
{{- end -}}
