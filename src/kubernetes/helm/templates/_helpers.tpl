{{/*
Expand the name of the chart.
*/}}
{{- define "cinemaabyss.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Create a default fully qualified app name.
We truncate at 63 chars because some Kubernetes name fields are limited to this (by the DNS naming spec).
If release name contains chart name it will be used as a full name.
*/}}
{{- define "cinemaabyss.fullname" -}}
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
{{- define "cinemaabyss.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Common labels
*/}}
{{- define "cinemaabyss.labels" -}}
helm.sh/chart: {{ include "cinemaabyss.chart" . }}
{{ include "cinemaabyss.selectorLabels" . }}
{{- if .Chart.AppVersion }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
{{- end }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end }}

{{/*
Selector labels
*/}}
{{- define "cinemaabyss.selectorLabels" -}}
app.kubernetes.io/name: {{ include "cinemaabyss.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end }}

{{/* Wait for TCP PostgreSQL readiness before applications call db.Ping(). */}}
{{- define "cinemaabyss.waitForDatabase" -}}
- name: wait-for-database
  image: "{{ .Values.database.image.repository }}:{{ .Values.database.image.tag }}"
  imagePullPolicy: {{ .Values.database.image.pullPolicy }}
  command: ["sh", "-ec", "until pg_isready; do sleep 2; done"]
  env:
    - name: PGHOST
      value: {{ .Values.database.host | quote }}
    - name: PGPORT
      value: {{ .Values.database.port | quote }}
    - name: PGUSER
      value: {{ .Values.database.user | quote }}
    - name: PGDATABASE
      value: {{ .Values.database.name | quote }}
  resources:
    requests:
      cpu: 10m
      memory: 32Mi
    limits:
      cpu: 100m
      memory: 64Mi
{{- end }}

{{/* Native Envoy starts before wait-for-database and exits with test pods. */}}
{{- define "cinemaabyss.istioAnnotations" -}}
{{- if .Values.istio.enabled }}
{{- if not (semverCompare ">=1.29.0-0" .Capabilities.KubeVersion.Version) }}
{{- fail "istio.enabled requires Kubernetes >= 1.29 with native sidecars enabled" }}
{{- end }}
sidecar.istio.io/nativeSidecar: "true"
{{- end }}
{{- end }}
