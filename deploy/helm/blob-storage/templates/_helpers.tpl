{{/*
Expand the name of the chart.
*/}}
{{- define "blob-storage.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Create a default fully qualified app name.
*/}}
{{- define "blob-storage.fullname" -}}
{{- if .Values.fullnameOverride }}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- $name := default .Chart.Name .Values.nameOverride }}
{{- if contains $name .Release.Name }}
{{- .Release.Name | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" }}
{{- end }}
{{- end }}
{{- end }}

{{/*
Create chart name and version as used by the chart label.
*/}}
{{- define "blob-storage.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Common labels
*/}}
{{- define "blob-storage.labels" -}}
helm.sh/chart: {{ include "blob-storage.chart" . }}
{{ include "blob-storage.selectorLabels" . }}
{{- if .Chart.AppVersion }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
{{- end }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end }}

{{/*
Selector labels
*/}}
{{- define "blob-storage.selectorLabels" -}}
app.kubernetes.io/name: {{ include "blob-storage.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end }}

{{/*
Create the name of the service account to use
*/}}
{{- define "blob-storage.serviceAccountName" -}}
{{- if .Values.serviceAccount.create }}
{{- default (include "blob-storage.fullname" .) .Values.serviceAccount.name }}
{{- else }}
{{- default "default" .Values.serviceAccount.name }}
{{- end }}
{{- end }}

{{/*
Generate membership peers list
*/}}
{{- define "blob-storage.membershipPeers" -}}
{{- $releaseName := include "blob-storage.fullname" . }}
{{- $peers := list }}
{{- range $i := until .Values.replicas }}
{{- $peers = append $peers (printf "%s-%d.%s-headless" $releaseName $i) }}
{{- end }}
{{- join "," $peers }}
{{- end }}

