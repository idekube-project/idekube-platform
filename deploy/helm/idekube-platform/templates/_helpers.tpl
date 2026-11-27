{{- define "idekube.fullname" -}}
{{- .Release.Name | trunc 40 | trimSuffix "-" -}}
{{- end -}}

{{- define "idekube.secretName" -}}
{{- .Values.existingSecret | default (dig "existingSecret" "" (.Values.global | default dict)) | default (include "idekube.fullname" .) -}}
{{- end -}}

{{- define "idekube.labels" -}}
app.kubernetes.io/name: idekube-platform
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" }}
{{- end -}}

{{/* Selector labels of one component: (dict "root" . "component" "apiserver") */}}
{{- define "idekube.selector" -}}
app.kubernetes.io/name: idekube-platform
app.kubernetes.io/instance: {{ .root.Release.Name }}
app.kubernetes.io/component: {{ .component }}
{{- end -}}

{{/* Image reference: (dict "root" . "image" .Values.apiserver.image) */}}
{{- define "idekube.image" -}}
{{- $registry := .root.Values.global.imageRegistry | default .image.registry -}}
{{- printf "%s/%s:%s" $registry .image.repository (.image.tag | default .root.Chart.AppVersion) -}}
{{- end -}}

{{- define "idekube.imagePullSecrets" -}}
{{- with .Values.global.imagePullSecrets }}
imagePullSecrets:
  {{- range . }}
  - name: {{ . }}
  {{- end }}
{{- end }}
{{- end -}}

{{- define "idekube.workspaceNamespace" -}}
{{- dig "workspaces" "namespace" "" .Values.worker | default (printf "%s-workspaces" .Release.Name) -}}
{{- end -}}

{{- define "idekube.externalUrl" -}}
{{- printf "%s://%s" (ternary "https" "http" .Values.ingress.tls.enabled) .Values.ingress.host -}}
{{- end -}}

{{- define "idekube.storageClass" -}}
{{- with .storageClass }}
storageClassName: {{ . }}
{{- end }}
{{- end -}}

{{/* Workspace hosts the pages may call: the local worker's and those listed. */}}
{{- define "idekube.connectSources" -}}
{{- $sources := list -}}
{{- with .Values.worker.workspaces.domain -}}
{{- $sources = append $sources (printf "%s://*.%s" $.Values.worker.workspaces.scheme .) -}}
{{- end -}}
{{- join " " (concat $sources .Values.frontend.connectSources) -}}
{{- end -}}
