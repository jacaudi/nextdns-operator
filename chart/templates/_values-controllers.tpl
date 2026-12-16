{{/*
Build controllers structure from flat values
*/}}
{{- define "nextdns-operator.values.controllers" -}}
controllers:
  main:
    type: deployment
    replicas: {{ .Values.controller.replicas }}
    strategy: {{ .Values.controller.strategy }}
    serviceAccount:
      identifier: main
    containers:
      main:
        image:
          repository: {{ .Values.image.repository }}
          {{- /* ci-build tags images v<semver>; appVersion is bare. An explicit image.tag renders verbatim. */}}
          tag: {{ .Values.image.tag | default (printf "v%s" (.Chart.AppVersion | trimPrefix "v")) | quote }}
          pullPolicy: {{ .Values.image.pullPolicy }}
        args:
          {{- if .Values.leaderElection.enabled }}
          - --leader-elect
          {{- end }}
          - --health-probe-bind-address=:8081
          - --metrics-bind-address=:8080
          - --gateway-class-name={{ .Values.gatewayAPI.gatewayClassName }}
        env:
          TZ: {{ .Values.timezone }}
        resources:
          {{- toYaml .Values.resources | nindent 10 }}
        securityContext:
          allowPrivilegeEscalation: false
          readOnlyRootFilesystem: true
          capabilities:
            drop:
              - ALL
        probes:
          liveness:
            enabled: true
            custom: true
            spec:
              httpGet:
                path: /healthz
                port: 8081
              initialDelaySeconds: 15
              periodSeconds: 20
          readiness:
            enabled: true
            custom: true
            spec:
              httpGet:
                path: /readyz
                port: 8081
              initialDelaySeconds: 5
              periodSeconds: 10
{{- end -}}
