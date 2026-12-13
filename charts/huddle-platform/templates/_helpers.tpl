{{/* The labels every object carries. huddle-go/platform-version is what the
drift guard (IMM-3120) reads to tell which platform chart version is applied. */}}
{{- define "huddle-platform.labels" -}}
{ app.kubernetes.io/part-of: huddle-go, huddle-go/platform-version: {{ .Chart.Version | quote }} }
{{- end }}

{{/* The node addresses as quoted CEL list items: 'a', 'b'. Fails when the
list is empty, as the old deploy script did for an empty value. */}}
{{- define "huddle-platform.nodeCIDRsCEL" -}}
{{- $items := list -}}
{{- range (required "nodeCIDRs must list every node address as a /32" .Values.nodeCIDRs) -}}
{{- $items = append $items (printf "'%s'" .) -}}
{{- end -}}
{{- join ", " $items -}}
{{- end }}

{{/*
admittedStorageClasses as a comma separated, validated string. The value is a
list; a string ("longhorn" or "longhorn,nfs", as `--set admittedStorageClasses=longhorn,nfs`
is easy to write) is read as a comma separated list. An empty or malformed
value fails the render: it never renders an empty or wrong list.
*/}}
{{- define "huddle-platform.admittedStorageClasses" -}}
{{- $raw := .Values.admittedStorageClasses -}}
{{- $list := list -}}
{{- if kindIs "string" $raw -}}
{{- range (splitList "," $raw) -}}
{{- if trim . -}}{{- $list = append $list (trim .) -}}{{- end -}}
{{- end -}}
{{- else if kindIs "slice" $raw -}}
{{- $list = $raw -}}
{{- else -}}
{{- fail "admittedStorageClasses must be a list of storage class names (or one comma separated string)" -}}
{{- end -}}
{{- if not $list -}}
{{- fail "admittedStorageClasses must list at least one storage class" -}}
{{- end -}}
{{- range $list -}}
{{- if not (kindIs "string" .) -}}
{{- fail (printf "admittedStorageClasses: %v is not a storage class name" .) -}}
{{- end -}}
{{- if not (regexMatch "^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$" .) -}}
{{- fail (printf "admittedStorageClasses: %q is not a storage class name" .) -}}
{{- end -}}
{{- end -}}
{{- join "," $list -}}
{{- end }}

{{/* The platform cap: the storage classes a sessions, repository workspace or
extra volume claim may use, as quoted CEL list items: 'longhorn'. Every class must be a DNS subdomain name, so a value cannot
break out of the CEL string. */}}
{{- define "huddle-platform.admittedStorageClassesCEL" -}}
{{- $items := list -}}
{{- range (splitList "," (include "huddle-platform.admittedStorageClasses" .)) -}}
{{- $items = append $items (printf "'%s'" .) -}}
{{- end -}}
{{- join ", " $items -}}
{{- end }}
