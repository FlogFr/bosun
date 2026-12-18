{{/* Name of the chart, overridable with nameOverride. */}}
{{- define "bosun.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/* Full name of the release's objects. */}}
{{- define "bosun.fullname" -}}
{{- if .Values.fullnameOverride }}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" }}
{{- else if contains (include "bosun.name" .) .Release.Name }}
{{- .Release.Name | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- printf "%s-%s" .Release.Name (include "bosun.name" .) | trunc 63 | trimSuffix "-" }}
{{- end }}
{{- end }}

{{- define "bosun.selectorLabels" -}}
app.kubernetes.io/name: {{ include "bosun.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end }}

{{- define "bosun.labels" -}}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" }}
{{ include "bosun.selectorLabels" . }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end }}

{{- define "bosun.serviceAccountName" -}}
{{- if .Values.serviceAccount.create }}
{{- default (include "bosun.fullname" .) .Values.serviceAccount.name }}
{{- else }}
{{- default "default" .Values.serviceAccount.name }}
{{- end }}
{{- end }}

{{/*
Bosun's configuration file. The chart owns listen and health: they must match
the container's ports and the mounted certificate.
*/}}
{{- define "bosun.config" -}}
{{- if not .Values.config.identityProviders }}
{{- fail "config.identityProviders: at least one identity provider is required" }}
{{- end }}
{{- $cfg := dict
  "listen" (dict "address" ":8443" "tlsCertFile" "/etc/bosun/tls/tls.crt" "tlsKeyFile" "/etc/bosun/tls/tls.key")
  "health" (dict "address" ":8081")
  "identityProviders" .Values.config.identityProviders }}
{{- with .Values.config.upstream }}{{ $_ := set $cfg "upstream" . }}{{ end }}
{{- with .Values.config.limits }}{{ $_ := set $cfg "limits" . }}{{ end }}
{{- toYaml $cfg }}
{{- end }}
