CLUSTER_NAME := discareer-local

.PHONY: cluster-up gateway-up secrets-up obs-up grafana mq-up rabbitmq deploy-core deploy-billing deploy-worker deploy-ai-gateway deploy-telemetry deploy-content deploy-assessment status test test-integration test-cover smoke lint scan cluster-down tf-fmt tf-validate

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

secrets-up:
	helm repo add external-secrets https://charts.external-secrets.io
	helm repo update
	helm upgrade --install external-secrets external-secrets/external-secrets \
		-n external-secrets --create-namespace \
		--set installCRDs=true
	kubectl wait --timeout=5m -n external-secrets \
		deployment/external-secrets --for=condition=Available

obs-up:
	kubectl apply -f platform/k8s/observability/otel-lgtm.yaml
	kubectl wait --timeout=5m -n observability deployment/otel-lgtm --for=condition=Available

grafana:
	@echo "Opening Grafana at http://localhost:3000 (admin / admin)"
	kubectl port-forward -n observability svc/otel-lgtm 3000:3000

mq-up:
	kubectl apply -f platform/k8s/messaging/local-rabbitmq.yaml
	kubectl wait --timeout=5m -n messaging deployment/rabbitmq --for=condition=Available

rabbitmq:
	@echo "Opening RabbitMQ Management UI at http://localhost:15672 (discareer / discareer)"
	kubectl port-forward -n messaging svc/rabbitmq 15672:15672

deploy-core:
	docker build -f services/core-api/Dockerfile -t discareer/core-api:local .
	kind load docker-image discareer/core-api:local --name $(CLUSTER_NAME)
	kubectl apply -f platform/k8s/security/firebase-jwt-policy.yaml
	kubectl apply -k services/core-api/deploy/overlays/local
	kubectl rollout restart deployment/core-api -n discareer
	kubectl rollout status deployment/core-api -n discareer

deploy-billing:
	docker build -f services/billing-service/Dockerfile -t discareer/billing-service:local .
	kind load docker-image discareer/billing-service:local --name $(CLUSTER_NAME)
	kubectl apply -k services/billing-service/deploy/overlays/local
	kubectl apply -f platform/k8s/security/firebase-jwt-policy.yaml -f platform/k8s/security/rate-limit-policy.yaml -f platform/k8s/security/network-policies.yaml
	kubectl rollout restart deployment/billing-service -n discareer
	kubectl rollout status deployment/billing-service -n discareer

deploy-worker:
	docker build -f services/worker-service/Dockerfile -t discareer/worker-service:local .
	kind load docker-image discareer/worker-service:local --name $(CLUSTER_NAME)
	kubectl apply -k services/worker-service/deploy/overlays/local
	kubectl apply -f platform/k8s/security/firebase-jwt-policy.yaml -f platform/k8s/security/rate-limit-policy.yaml -f platform/k8s/security/network-policies.yaml
	kubectl rollout restart deployment/worker-service -n discareer
	kubectl rollout status deployment/worker-service -n discareer

deploy-ai-gateway:
	docker build -f services/ai-gateway/Dockerfile -t discareer/ai-gateway:local .
	kind load docker-image discareer/ai-gateway:local --name $(CLUSTER_NAME)
	kubectl apply -f platform/k8s/security/network-policies.yaml
	kubectl apply -k services/ai-gateway/deploy/overlays/local
	kubectl rollout restart deployment/ai-gateway -n discareer
	kubectl rollout status deployment/ai-gateway -n discareer

status:
	kubectl get nodes -o wide
	kubectl get pods -A

deploy-telemetry:
	docker build -f services/telemetry-service/Dockerfile -t discareer/telemetry-service:local .
	kind load docker-image discareer/telemetry-service:local --name $(CLUSTER_NAME)
	kubectl apply -k services/telemetry-service/deploy/overlays/local
	kubectl apply -f platform/k8s/security/rate-limit-policy.yaml -f platform/k8s/security/network-policies.yaml
	kubectl rollout restart deployment/telemetry-service -n discareer
	kubectl rollout status deployment/telemetry-service -n discareer

deploy-content:
	docker build -f services/content-service/Dockerfile -t discareer/content-service:local .
	kind load docker-image discareer/content-service:local --name $(CLUSTER_NAME)
	kubectl apply -k services/content-service/deploy/overlays/local
	kubectl apply -f platform/k8s/security/firebase-jwt-policy.yaml -f platform/k8s/security/rate-limit-policy.yaml -f platform/k8s/security/network-policies.yaml
	kubectl rollout restart deployment/content-service -n discareer
	kubectl rollout status deployment/content-service -n discareer

deploy-assessment:
	docker build -f services/assessment-service/Dockerfile -t discareer/assessment-service:local .
	kind load docker-image discareer/assessment-service:local --name $(CLUSTER_NAME)
	kubectl apply -k services/assessment-service/deploy/overlays/local
	kubectl apply -f platform/k8s/security/firebase-jwt-policy.yaml -f platform/k8s/security/rate-limit-policy.yaml -f platform/k8s/security/network-policies.yaml
	kubectl rollout restart deployment/assessment-service -n discareer
	kubectl rollout status deployment/assessment-service -n discareer

test:
	cd packages/proto && buf lint
	cd packages/events && go test -v -race -cover ./...
	cd packages/observability && go test -v -race -cover ./...
	cd packages/aiclient && go test -v -race -cover ./...
	cd packages/cms && go test -v -race -cover ./...
	cd packages/testkit && go test -v -race -cover ./...
	cd services/core-api && go test -v -race -cover ./...
	cd services/billing-service && go test -v -race -cover ./...
	cd services/worker-service && go test -v -race -cover ./...
	cd services/ai-gateway && go test -v -race -cover ./...
	cd services/telemetry-service && go test -v -race -cover ./...
	cd services/content-service && go test -v -race -cover ./...
	cd services/assessment-service && go test -v -race -cover ./...

test-integration:
	cd packages/testkit && go test -tags=integration -v -race -timeout 5m ./...
	cd services/core-api && go test -tags=integration -v -race -timeout 5m ./...
	cd services/billing-service && go test -tags=integration -v -race -timeout 5m ./...
	cd services/worker-service && go test -tags=integration -v -race -timeout 5m ./...
	cd services/ai-gateway && go test -tags=integration -v -race -timeout 5m ./...
	cd services/content-service && go test -tags=integration -v -race -timeout 5m ./...
	cd services/assessment-service && go test -tags=integration -v -race -timeout 5m ./...

test-cover:
	@for dir in packages/events packages/observability packages/aiclient packages/cms packages/testkit services/core-api services/billing-service services/worker-service services/ai-gateway services/telemetry-service services/content-service services/assessment-service; do \
		echo "=== Coverage: $$dir ==="; \
		(cd "$$dir" && go test -race -cover ./...); \
	done

smoke:
	./scripts/smoke-local.sh

lint:
	./scripts/check-hexagonal.sh
	cd packages/proto && buf lint
	cd packages/events && go vet ./...
	cd packages/observability && go vet ./...
	cd packages/aiclient && go vet ./...
	cd packages/cms && go vet ./...
	cd packages/testkit && go vet ./... && go vet -tags=integration ./...
	cd services/core-api && go vet ./... && go vet -tags=integration ./...
	cd services/billing-service && go vet ./... && go vet -tags=integration ./...
	cd services/worker-service && go vet ./... && go vet -tags=integration ./...
	cd services/ai-gateway && go vet ./... && go vet -tags=integration ./...
	cd services/telemetry-service && go vet ./...
	cd services/content-service && go vet ./... && go vet -tags=integration ./...
	cd services/assessment-service && go vet ./... && go vet -tags=integration ./...
	kubeconform -strict -summary -ignore-missing-schemas \
		platform/k8s/gateway/ \
		platform/k8s/security/ \
		platform/k8s/observability/ \
		platform/k8s/messaging/
	kubectl kustomize services/core-api/deploy/overlays/local | kubeconform -strict -summary -ignore-missing-schemas
	kubectl kustomize services/billing-service/deploy/overlays/local | kubeconform -strict -summary -ignore-missing-schemas
	kubectl kustomize services/worker-service/deploy/overlays/local | kubeconform -strict -summary -ignore-missing-schemas
	kubectl kustomize services/ai-gateway/deploy/overlays/local | kubeconform -strict -summary -ignore-missing-schemas
	kubectl kustomize services/telemetry-service/deploy/overlays/local | kubeconform -strict -summary -ignore-missing-schemas
	kubectl kustomize services/content-service/deploy/overlays/local | kubeconform -strict -summary -ignore-missing-schemas
	kubectl kustomize services/assessment-service/deploy/overlays/local | kubeconform -strict -summary -ignore-missing-schemas
	kubectl kustomize services/assessment-service/deploy/overlays/cloud-lab | kubeconform -strict -summary -ignore-missing-schemas

scan:
	gitleaks detect --source . --redact --verbose
	gitleaks detect --source . --redact --no-git --verbose
	trivy image --severity CRITICAL,HIGH --ignore-unfixed --exit-code 1 discareer/core-api:local
	trivy image --severity CRITICAL,HIGH --ignore-unfixed --exit-code 1 discareer/billing-service:local
	trivy image --severity CRITICAL,HIGH --ignore-unfixed --exit-code 1 discareer/worker-service:local
	trivy image --severity CRITICAL,HIGH --ignore-unfixed --exit-code 1 discareer/ai-gateway:local
	trivy image --severity CRITICAL,HIGH --ignore-unfixed --exit-code 1 discareer/telemetry-service:local
	trivy image --severity CRITICAL,HIGH --ignore-unfixed --exit-code 1 discareer/content-service:local
	trivy image --severity CRITICAL,HIGH --ignore-unfixed --exit-code 1 discareer/assessment-service:local

cluster-down:
	kind delete cluster --name $(CLUSTER_NAME)

tf-fmt:
	terraform fmt -recursive

tf-validate:
	terraform fmt -check -recursive
	for dir in \
		platform/terraform/bootstrap \
		platform/terraform/environments/dev \
		services/core-api/infra/terraform \
		services/billing-service/infra/terraform \
		services/worker-service/infra/terraform \
		services/ai-gateway/infra/terraform \
		services/telemetry-service/infra/terraform \
		services/content-service/infra/terraform \
		services/assessment-service/infra/terraform; do \
		echo "=== Validating $$dir ==="; \
		(cd "$$dir" && terraform init -backend=false -input=false >/dev/null && terraform validate); \
	done
