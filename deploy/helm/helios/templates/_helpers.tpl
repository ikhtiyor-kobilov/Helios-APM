{{/*
Names. Standard Helm boilerplate: a release-scoped full name, truncated to the
63 characters Kubernetes allows for a label value, so two releases in one
namespace never collide.
*/}}
{{- define "helios.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "helios.fullname" -}}
{{- if .Values.fullnameOverride -}}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-%s" .Release.Name (include "helios.name" .) | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}

{{- define "helios.labels" -}}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" }}
app.kubernetes.io/name: {{ include "helios.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end -}}

{{- define "helios.serviceAccountName" -}}
{{- if .Values.serviceAccount.create -}}
{{- default (include "helios.fullname" .) .Values.serviceAccount.name -}}
{{- else -}}
{{- default "default" .Values.serviceAccount.name -}}
{{- end -}}
{{- end -}}

{{- define "helios.image" -}}
{{ .Values.image.repository }}:{{ .Values.image.tag | default .Chart.AppVersion }}
{{- end -}}

{{/*
The console image. Its tag follows the Go image's unless set: the two are
built from one commit, and a console newer than its API calls endpoints that
are not there yet.
*/}}
{{- define "helios.consoleImage" -}}
{{ .Values.console.image.repository }}:{{ .Values.console.image.tag | default .Values.image.tag | default .Chart.AppVersion }}
{{- end -}}

{{/*
The environment every HELIOS process shares.

It is one template rather than one block per Deployment because the API and the
collector must agree about where storage is: two lists that have to stay
identical are two lists that stop being identical.

Passwords come from Secrets by reference. Templating them into the manifest
would put them in `helm get values`, which is printed in CI logs.
*/}}
{{- define "helios.env" -}}
- name: HELIOS_CLICKHOUSE_ADDR
  value: {{ printf "%s:%v" .Values.clickhouse.host .Values.clickhouse.port | quote }}
- name: HELIOS_CLICKHOUSE_DATABASE
  value: {{ .Values.clickhouse.database | quote }}
- name: HELIOS_CLICKHOUSE_USER
  value: {{ .Values.clickhouse.user | quote }}
- name: HELIOS_CLICKHOUSE_PASSWORD
  valueFrom:
    secretKeyRef:
      name: {{ .Values.clickhouse.existingSecret }}
      key: {{ .Values.clickhouse.passwordKey }}
- name: HELIOS_POSTGRES_HOST
  value: {{ .Values.postgres.host | quote }}
- name: HELIOS_POSTGRES_PORT
  value: {{ .Values.postgres.port | quote }}
- name: HELIOS_POSTGRES_DATABASE
  value: {{ .Values.postgres.database | quote }}
- name: HELIOS_POSTGRES_USER
  value: {{ .Values.postgres.user | quote }}
- name: HELIOS_POSTGRES_PASSWORD
  valueFrom:
    secretKeyRef:
      name: {{ .Values.postgres.existingSecret }}
      key: {{ .Values.postgres.passwordKey }}
{{- if .Values.bootstrap.existingSecret }}
- name: HELIOS_BOOTSTRAP_EMAIL
  valueFrom:
    secretKeyRef:
      name: {{ .Values.bootstrap.existingSecret }}
      key: {{ .Values.bootstrap.emailKey }}
- name: HELIOS_BOOTSTRAP_PASSWORD
  valueFrom:
    secretKeyRef:
      name: {{ .Values.bootstrap.existingSecret }}
      key: {{ .Values.bootstrap.passwordKey }}
{{- end }}
{{- range $key, $value := .Values.env }}
- name: {{ $key }}
  value: {{ $value | quote }}
{{- end }}
{{- end -}}

{{/*
Egress for every HELIOS pod once networkPolicy.egress.restrict is on: DNS, the
two storage ports, and whatever the operator adds. One definition, because
the API, the collector and the migration Job reach storage the same way.
*/}}
{{- define "helios.networkPolicyEgress" -}}
{{- $root := . -}}
{{- if $root.Values.networkPolicy.egress.restrict }}
  egress:
    # DNS, wherever the cluster runs it: the storage hosts are names.
    - ports:
        - {protocol: UDP, port: 53}
        - {protocol: TCP, port: 53}
    # Storage by port and not by address. It lives outside this release, often
    # outside the cluster, and a NetworkPolicy cannot select a host name.
    - ports:
        - {protocol: TCP, port: {{ $root.Values.clickhouse.port }}}
        - {protocol: TCP, port: {{ $root.Values.postgres.port }}}
    {{- with $root.Values.networkPolicy.egress.extra }}
    {{- toYaml . | nindent 4 }}
    {{- end }}
{{- end }}
{{- end }}
