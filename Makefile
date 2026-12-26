CLUSTER_NAME := discareer-local

.PHONY: cluster-up gateway-up cluster-down status

cluster-up:
	kind create cluster --config local/kind-config.yaml
	kubectl cluster-info --context kind-$(CLUSTER_NAME)

gateway-up:
	helm upgrade --install eg oci://docker.io/envoyproxy/gateway-helm \
		-n envoy-gateway-system --create-namespace
	kubectl wait --timeout=5m -n envoy-gateway-system \
		deployment/envoy-gateway --for=condition=Available
	kubectl apply -f platform/k8s/gateway/local-gateway.yaml
	kubectl get gateway -n envoy-gateway-system

status:
	kubectl get nodes -o wide
	kubectl get pods -A

cluster-down:
	kind delete cluster --name $(CLUSTER_NAME)

deploy-core:
	docker build -f services/core-api/Dockerfile -t discareer/core-api:local .
	kind load docker-image discareer/core-api:local --name $(CLUSTER_NAME)
	kubectl apply -f services/core-api/deploy/k8s.yaml
	kubectl rollout restart deployment/core-api -n discareer
	kubectl rollout status deployment/core-api -n discareer

deploy-billing:
	docker build -f services/billing-service/Dockerfile -t discareer/billing-service:local .
	kind load docker-image discareer/billing-service:local --name $(CLUSTER_NAME)
	kubectl apply -f services/billing-service/deploy/k8s.yaml
	kubectl rollout restart deployment/billing-service -n discareer
	kubectl rollout status deployment/billing-service -n discareer

secrets-up:
	helm repo add external-secrets https://charts.external-secrets.io
	helm repo update
	helm upgrade --install external-secrets external-secrets/external-secrets \
		-n external-secrets --create-namespace \
		--set installCRDs=true
	kubectl wait --timeout=5m -n external-secrets \
		deployment/external-secrets --for=condition=Available

test:
	cd packages/proto && buf lint
	cd services/core-api && go test -v -race ./...
	cd services/billing-service && go test -v -race ./...