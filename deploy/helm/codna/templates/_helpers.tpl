{{- define "codna.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "codna.fullname" -}}
{{- if .Values.fullnameOverride -}}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-%s" .Release.Name (include "codna.name" .) | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}

{{- define "codna.labels" -}}
app.kubernetes.io/name: {{ include "codna.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" }}
{{- end -}}

{{/* The server's pods: what the Deployment and the Service select. */}}
{{- define "codna.selectorLabels" -}}
app.kubernetes.io/name: {{ include "codna.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/component: server
{{- end -}}

{{- define "codna.secretName" -}}
{{- if .Values.secrets.existingSecret -}}
{{- .Values.secrets.existingSecret -}}
{{- else -}}
{{- include "codna.fullname" . -}}
{{- end -}}
{{- end -}}

{{/*
The Secret the migration hook reads. A pre-install hook runs before the
release's own Secret exists, so without existingSecret the hook brings a copy
of the two keys it needs and Helm removes it when the hook has finished.
*/}}
{{- define "codna.migrateSecretName" -}}
{{- if .Values.secrets.existingSecret -}}
{{- .Values.secrets.existingSecret -}}
{{- else -}}
{{- printf "%s-migrate" (include "codna.fullname" .) -}}
{{- end -}}
{{- end -}}

{{- define "codna.image" -}}
{{- printf "%s:%s" .Values.image.repository (default .Chart.AppVersion .Values.image.tag) -}}
{{- end -}}

{{/* Fails the render early, with what to set, when a chart-made Secret lacks a value. */}}
{{- define "codna.checkSecrets" -}}
{{- if not .Values.secrets.existingSecret -}}
{{- if not .Values.secrets.sessionSecret -}}
{{- fail "Set secrets.sessionSecret (openssl rand -hex 32), or point secrets.existingSecret at a Secret you manage." -}}
{{- end -}}
{{- if not .Values.secrets.databaseURL -}}
{{- fail "Set secrets.databaseURL, or point secrets.existingSecret at a Secret you manage." -}}
{{- end -}}
{{- if not .Values.secrets.typesenseAPIKey -}}
{{- fail "Set secrets.typesenseAPIKey, or point secrets.existingSecret at a Secret you manage." -}}
{{- end -}}
{{- end -}}
{{- end -}}
