{{/*
Build serviceMonitor structure from flat values
*/}}
{{- define "nextdns-operator.values.servicemonitor" -}}
{{- if .Values.metrics.serviceMonitor.enabled }}
serviceMonitor:
  main:
    enabled: true
    # By identifier: the library resolves it to the rendered Service name,
    # which is what the Service's app.kubernetes.io/service label carries.
    # serviceName would be taken as that name verbatim.
    service:
      identifier: main
    endpoints:
      - port: metrics
        scheme: http
        path: /metrics
        interval: {{ .Values.metrics.serviceMonitor.interval }}
        scrapeTimeout: {{ .Values.metrics.serviceMonitor.scrapeTimeout }}
{{- end }}
{{- end -}}
