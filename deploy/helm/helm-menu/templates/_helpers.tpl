{{- define "helm-menu.fullname" -}}
{{- if contains .Chart.Name .Release.Name -}}{{ .Release.Name | trunc 63 | trimSuffix "-" }}
{{- else -}}{{ printf "%s-%s" .Release.Name .Chart.Name | trunc 63 | trimSuffix "-" }}{{- end -}}
{{- end -}}

{{- define "helm-menu.labels" -}}
app.kubernetes.io/name: {{ .Chart.Name }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/version: {{ regexReplaceAll "[^A-Za-z0-9._-]" (.Values.image.tag | default .Chart.AppVersion) "_" | trunc 63 | trimAll "_.-" | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version }}
{{- end -}}

{{- define "helm-menu.selector" -}}
app.kubernetes.io/name: {{ .Chart.Name }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{- define "helm-menu.serviceAccount" -}}
{{- if .Values.serviceAccount.create -}}{{ default (include "helm-menu.fullname" .) .Values.serviceAccount.name }}
{{- else -}}{{ default "default" .Values.serviceAccount.name }}{{- end -}}
{{- end -}}

{{/* the image: a tag (default: appVersion, as the semver tags of the image workflow), <tag>@sha256:<digest> from
     Argo CD Image Updater, or a bare sha256:<digest> */}}
{{- define "helm-menu.image" -}}
{{- $tag := .Values.image.tag | default .Chart.AppVersion -}}
{{- if hasPrefix "sha256:" $tag -}}{{ .Values.image.repository }}@{{ $tag }}
{{- else -}}{{ .Values.image.repository }}:{{ $tag }}{{- end -}}
{{- end -}}

{{- define "helm-menu.root" -}}
{{- if .Values.git.path -}}/git/repo/{{ trimAll "/" .Values.git.path }}{{- else -}}/git/repo{{- end -}}
{{- end -}}

{{/* git-sync container; one-time (init) or periodic (sidecar) */}}
{{- define "helm-menu.gitSync" -}}
- name: {{ .name }}
  image: "{{ .ctx.Values.git.image.repository }}:{{ .ctx.Values.git.image.tag }}"
  args:
    - --repo={{ required "set forgejo.url or git.repo" .ctx.Values.git.repo }}
    - --ref={{ .ctx.Values.git.ref }}
    - --root=/git
    - --link=repo
    - --depth=1
    {{- if .oneTime }}
    - --one-time
    {{- else }}
    - --period={{ .ctx.Values.git.period }}
    {{- end }}
    {{- if .ctx.Values.git.sshSecret }}
    - --ssh-key-file=/etc/git-secret/ssh
    - --ssh-known-hosts=true
    - --ssh-known-hosts-file=/etc/git-secret/known_hosts
    {{- end }}
  env:
    - name: HOME
      value: /tmp
  securityContext:
    allowPrivilegeEscalation: false
    readOnlyRootFilesystem: true
    capabilities: { drop: [ALL] }
  resources: {{- toYaml .ctx.Values.git.resources | nindent 4 }}
  volumeMounts:
    - { name: git, mountPath: /git }
    - { name: tmp, mountPath: /tmp, subPath: git-sync }
    {{- if .ctx.Values.git.sshSecret }}
    - { name: git-secret, mountPath: /etc/git-secret, readOnly: true }
    {{- end }}
{{- end -}}
