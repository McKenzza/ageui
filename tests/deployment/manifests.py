"""Render only the two application Deployments and Services from Compose."""
import json
import sys

services = json.load(sys.stdin)["services"]
image, *addresses = sys.argv[1:]
aliases = [{"ip": addr, "hostnames": [host]} for host, addr in
           zip(["database", "directory", "agent-a", "agent-b"], addresses, strict=True)]
items = []
for name, port, path in (("backend", 8081, "/api/readyz"), ("frontend", 8080, "/healthz")):
    labels = {"app": name}
    container = {
        "name": name, "image": image, "imagePullPolicy": "Never",
        "command": ["/" + name], "args": services[name]["command"],
        "securityContext": {"allowPrivilegeEscalation": False, "readOnlyRootFilesystem": True,
                            "capabilities": {"drop": ["ALL"]}},
        "readinessProbe": {"httpGet": {"path": path, "port": port}, "periodSeconds": 2},
    }
    pod = {"containers": [container], "automountServiceAccountToken": False,
           "terminationGracePeriodSeconds": 5,
           "securityContext": {"runAsNonRoot": True, "runAsUser": 1000, "fsGroup": 1000,
                               "seccompProfile": {"type": "RuntimeDefault"}}}
    if name == "backend":
        pod["hostAliases"] = aliases
        pod["volumes"] = [{"name": "tls", "secret": {"secretName": "mtls", "defaultMode": 0o440}},
                          {"name": "tmp", "emptyDir": {}}]
        container["volumeMounts"] = [{"name": "tls", "mountPath": "/tls", "readOnly": True},
                                     {"name": "tmp", "mountPath": "/tmp"}]
        container["envFrom"] = [{"secretRef": {"name": "db"}}]
    items.append({"apiVersion": "apps/v1", "kind": "Deployment", "metadata": {"name": name},
                  "spec": {"selector": {"matchLabels": labels}, "replicas": 1,
                           "template": {"metadata": {"labels": labels}, "spec": pod}}})
    items.append({"apiVersion": "v1", "kind": "Service", "metadata": {"name": name},
                  "spec": {"selector": labels, "ports": [{"port": port}]}})
json.dump({"apiVersion": "v1", "kind": "List", "items": items}, sys.stdout)
