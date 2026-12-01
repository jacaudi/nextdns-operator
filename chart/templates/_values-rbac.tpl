{{/*
RBAC configuration for nextdns-operator
AUTO-GENERATED from config/rbac/role.yaml - DO NOT EDIT MANUALLY
Run 'task generate-helm-rbac' to regenerate after updating kubebuilder markers.
*/}}
{{- define "nextdns-operator.values.rbac" -}}
{{- if .Values.rbac.enabled }}
rbac:
  roles:
    main:
      enabled: true
      type: ClusterRole
      rules:
        - apiGroups:
            - ""
          resources:
            - configmaps
            - services
          verbs:
            - create
            - delete
            - get
            - list
            - patch
            - update
            - watch
        - apiGroups:
            - ""
          resources:
            - pods
          verbs:
            - get
            - list
            - watch
        - apiGroups:
            - ""
          resources:
            - secrets
          verbs:
            - get
        - apiGroups:
            - ""
            - events.k8s.io
          resources:
            - events
          verbs:
            - create
            - patch
        - apiGroups:
            - apps
          resources:
            - daemonsets
            - deployments
          verbs:
            - create
            - delete
            - get
            - list
            - patch
            - update
            - watch
        - apiGroups:
            - coordination.k8s.io
          resources:
            - leases
          verbs:
            - create
            - delete
            - get
            - list
            - patch
            - update
            - watch
        - apiGroups:
            - gateway.envoyproxy.io
          resources:
            - envoyproxies
          verbs:
            - create
            - delete
            - get
            - list
            - patch
            - update
            - watch
        - apiGroups:
            - gateway.networking.k8s.io
          resources:
            - gatewayclasses
            - referencegrants
          verbs:
            - get
            - list
            - watch
        - apiGroups:
            - gateway.networking.k8s.io
          resources:
            - gateways
            - tcproutes
            - udproutes
          verbs:
            - create
            - delete
            - get
            - list
            - patch
            - update
            - watch
        - apiGroups:
            - gateway.networking.k8s.io
          resources:
            - gateways/status
          verbs:
            - get
        - apiGroups:
            - nextdns.io
          resources:
            - nextdnsallowlists
            - nextdnscorednses
            - nextdnsdenylists
            - nextdnsprofiles
            - nextdnstldlists
          verbs:
            - create
            - delete
            - get
            - list
            - patch
            - update
            - watch
        - apiGroups:
            - nextdns.io
          resources:
            - nextdnsallowlists/finalizers
            - nextdnscorednses/finalizers
            - nextdnsdenylists/finalizers
            - nextdnsprofiles/finalizers
            - nextdnstldlists/finalizers
          verbs:
            - update
        - apiGroups:
            - nextdns.io
          resources:
            - nextdnsallowlists/status
            - nextdnscorednses/status
            - nextdnsdenylists/status
            - nextdnsprofiles/status
            - nextdnstldlists/status
          verbs:
            - get
            - patch
            - update
        - apiGroups:
            - policy
          resources:
            - poddisruptionbudgets
          verbs:
            - create
            - delete
            - get
            - list
            - patch
            - update
            - watch
  bindings:
    main:
      enabled: true
      type: ClusterRoleBinding
      roleRef:
        identifier: main
      subjects:
        - identifier: main
{{- end }}
{{- end -}}
