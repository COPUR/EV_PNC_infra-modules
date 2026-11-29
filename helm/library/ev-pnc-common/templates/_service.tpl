{{- define "ev-pnc-common.service" -}}
apiVersion: v1
kind: Service
metadata:
  name: {{ .Values.fullname }}
spec:
  type: ClusterIP
  selector:
    app.kubernetes.io/name: {{ .Values.name }}
  ports:
    - name: http
      port: {{ .Values.service.port | default 8080 }}
      targetPort: http
{{- end -}}
