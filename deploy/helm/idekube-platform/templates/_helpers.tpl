{{- define "idekube-platform.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{/* Room for the longest suffix, -all-in-one, within a 63-character name. */}}
{{- define "idekube-platform.fullname" -}}
{{- default .Release.Name .Values.fullnameOverride | trunc 52 | trimSuffix "-" -}}
{{- end -}}

{{- define "idekube-platform.selectorLabels" -}}
app.kubernetes.io/name: {{ include "idekube-platform.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{- define "idekube-platform.labels" -}}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{ include "idekube-platform.selectorLabels" . }}
app.kubernetes.io/version: {{ include "idekube-platform.imageTag" . | quote }}
app.kubernetes.io/part-of: idekube
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end -}}

{{- define "idekube-platform.imageTag" -}}
{{- $tag := default .Chart.AppVersion .Values.image.tag -}}
{{- if or (not $tag) (eq $tag "latest") -}}
{{- fail "image.tag must name a pinned image tag, not latest" -}}
{{- end -}}
{{- $tag -}}
{{- end -}}

{{- define "idekube-platform.image" -}}
{{- printf "%s:%s" .Values.image.repository (include "idekube-platform.imageTag" .) -}}
{{- end -}}

{{- define "idekube-platform.serviceAccountName" -}}
{{- if .Values.serviceAccount.create -}}
{{- default (include "idekube-platform.fullname" .) .Values.serviceAccount.name -}}
{{- else -}}
{{- required "serviceAccount.name is required when serviceAccount.create is false" .Values.serviceAccount.name -}}
{{- end -}}
{{- end -}}

{{/* The component whose pods serve the API: all-in-one or server. */}}
{{- define "idekube-platform.apiComponent" -}}
{{- if .Values.allInOne.enabled -}}all-in-one{{- else -}}server{{- end -}}
{{- end -}}

{{- define "idekube-platform.configDir" -}}/etc/idekube/config{{- end -}}
{{- define "idekube-platform.configFile" -}}idekube-platform.yaml{{- end -}}

{{/*
The platform configuration file: .Values.config plus the keys the chart owns. A chart-owned key set in .Values.config
fails the render instead of being overridden silently.
*/}}
{{- define "idekube-platform.config" -}}
{{- $config := deepCopy (.Values.config | default dict) -}}
{{- $owned := dict
  "server.listen" "ports.api"
  "observability.metrics.listen" "ports.ops"
  "observability.audit.localFile.dir" "auditVolume.mountPath"
  "db.dsn" "database.dsnSecret"
  "db.listenDsn" "database.listenDsnSecret" -}}
{{- range $key, $owner := $owned -}}
{{- $node := $config -}}
{{- $found := true -}}
{{- range $segment := splitList "." $key -}}
{{- if and $found (kindIs "map" $node) (hasKey $node $segment) -}}
{{- $node = get $node $segment -}}
{{- else -}}
{{- $found = false -}}
{{- end -}}
{{- end -}}
{{- if $found -}}
{{- fail (printf "config.%s is set by the chart from %s; set that value instead" $key $owner) -}}
{{- end -}}
{{- end -}}
{{- $db := dict "dsn" "${env:IDEKUBE_DB_DSN}" -}}
{{- if .Values.database.listenDsnSecret.name -}}
{{- $_ := set $db "listenDsn" "${env:IDEKUBE_DB_LISTEN_DSN}" -}}
{{- end -}}
{{- $owner := dict
  "server" (dict "listen" (printf ":%d" (int .Values.ports.api)))
  "observability" (dict
    "metrics" (dict "listen" (printf ":%d" (int .Values.ports.ops)))
    "audit" (dict "localFile" (dict "dir" (printf "%s/audit" (trimSuffix "/" .Values.auditVolume.mountPath)))))
  "db" $db -}}
{{- $config = mergeOverwrite $config $owner -}}
{{- if .Values.keyProvider.file.enabled -}}
{{- $plugins := get $config "plugins" | default list -}}
{{- range $plugins -}}
{{- if eq (get . "extensionPoint") "crypto.keyprovider.v1" -}}
{{- fail "config.plugins has a crypto.keyprovider.v1 entry while keyProvider.file.enabled is true; disable one of them" -}}
{{- end -}}
{{- end -}}
{{- $keyFile := printf "%s/%s" (trimSuffix "/" .Values.keyProvider.file.mountPath) .Values.keyProvider.file.secretKey -}}
{{- $entry := dict "name" "file" "extensionPoint" "crypto.keyprovider.v1" "mode" "builtin" "required" true "config" (dict "keyFile" $keyFile) -}}
{{- $_ := set $config "plugins" (prepend $plugins $entry) -}}
{{- end -}}
{{- toYaml $config -}}
{{- end -}}
