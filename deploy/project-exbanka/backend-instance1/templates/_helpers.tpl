{{- define "exbanka-backend.labels" -}}
app.kubernetes.io/managed-by: {{ .Release.Service }}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{- end }}

{{- define "exbanka-backend.podSecurityContext" -}}
securityContext:
  seccompProfile:
    type: RuntimeDefault
{{- end }}

{{- define "exbanka-backend.containerSecurityContext" -}}
securityContext:
  allowPrivilegeEscalation: false
{{- end }}

{{- define "exbanka-backend.rolloutAnnotation" -}}
{{- if .Values.global.forceRollout }}
rollout/restartedAt: {{ .Values.global.forceRollout | quote }}
{{- end }}
{{- end }}

{{- define "exbanka-backend.keelAnnotations" -}}
keel.sh/policy: {{ .Values.keel.policy | quote }}
keel.sh/trigger: {{ .Values.keel.trigger | quote }}
keel.sh/pollSchedule: {{ .Values.keel.pollSchedule | quote }}
keel.sh/match-tag: {{ .Values.keel.matchTag | quote }}
{{- end }}

{{- /* Variables read from the Secret. Call with (dict "root" $ "secretEnv" <map>). */ -}}
{{- define "exbanka-backend.secretEnv" -}}
{{- $global := .root.Values.global -}}
{{- range $name, $key := .secretEnv }}
- name: {{ $name }}
  valueFrom:
    secretKeyRef:
      name: {{ $global.secretName }}
      key: {{ $key }}
      {{- if has $key $global.optionalSecretKeys }}
      optional: true
      {{- end }}
{{- end }}
{{- end }}
