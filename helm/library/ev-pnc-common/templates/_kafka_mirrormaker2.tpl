{{- define "ev-pnc-common.kafkaMirrorMaker2" -}}
apiVersion: kafka.strimzi.io/v1beta2
kind: KafkaMirrorMaker2
metadata:
  name: {{ .Values.mirrormaker2.name }}
  labels:
    app.kubernetes.io/name: {{ .Values.mirrormaker2.name }}
    project: {{ .Values.tags.project }}
    component: {{ .Values.tags.component }}
    env: {{ .Values.tags.env }}
    owner: {{ .Values.tags.owner }}
spec:
  version: {{ .Values.mirrormaker2.kafkaVersion | default "4.3.2" }}
  replicas: {{ .Values.mirrormaker2.replicas | default 2 }}
  connectCluster: {{ .Values.mirrormaker2.targetCluster.alias }}
  clusters:
    - alias: {{ .Values.mirrormaker2.sourceCluster.alias }}
      bootstrapServers: {{ .Values.mirrormaker2.sourceCluster.bootstrapServers }}
      tls:
        trustedCertificates:
          - secretName: {{ .Values.mirrormaker2.sourceCluster.caSecretName }}
            certificate: ca.crt
      authentication:
        type: tls
        certificateAndKey:
          secretName: {{ .Values.mirrormaker2.sourceCluster.mtlsSecretName }}
          certificate: user.crt
          key: user.key
      config:
        ssl.protocol: TLSv1.3
    - alias: {{ .Values.mirrormaker2.targetCluster.alias }}
      bootstrapServers: {{ .Values.mirrormaker2.targetCluster.bootstrapServers }}
      tls:
        trustedCertificates:
          - secretName: {{ .Values.mirrormaker2.targetCluster.caSecretName }}
            certificate: ca.crt
      authentication:
        type: tls
        certificateAndKey:
          secretName: {{ .Values.mirrormaker2.targetCluster.mtlsSecretName }}
          certificate: user.crt
          key: user.key
      config:
        ssl.protocol: TLSv1.3
        config.storage.replication.factor: 3
        offset.storage.replication.factor: 3
        status.storage.replication.factor: 3
        min.insync.replicas: 2
        unclean.leader.election.enable: false
  mirrors:
    - sourceCluster: {{ .Values.mirrormaker2.sourceCluster.alias }}
      targetCluster: {{ .Values.mirrormaker2.targetCluster.alias }}
      sourceConnector:
        tasksMax: {{ .Values.mirrormaker2.tasksMax | default 4 }}
        config:
          replication.factor: 3
          min.insync.replicas: 2
          offset-syncs.topic.replication.factor: 3
          replication.policy.class: org.apache.kafka.connect.mirror.DefaultReplicationPolicy
          sync.topic.acls.enabled: false
          producer.override.acks: all
          producer.override.enable.idempotence: true
          producer.override.compression.type: lz4
      heartbeatConnector:
        config:
          heartbeats.topic.replication.factor: 3
      checkpointConnector:
        config:
          checkpoints.topic.replication.factor: 3
          sync.group.offsets.enabled: true
          sync.group.offsets.interval.seconds: {{ .Values.mirrormaker2.offsetSyncIntervalSeconds | default 30 }}
          replication.policy.class: org.apache.kafka.connect.mirror.DefaultReplicationPolicy
      topicsPattern: {{ join "|" .Values.mirrormaker2.topicsAllowlist | quote }}
  template:
    pod:
      securityContext:
        runAsNonRoot: true
        runAsUser: 10001
        seccompProfile:
          type: RuntimeDefault
{{- end -}}
