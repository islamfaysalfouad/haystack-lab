# Haystack lab shortcuts. Run from the repo root in WSL.
.PHONY: up deploy demo loadtest monitor status stop start down

up:      ## build everything from nothing (infra + deploy + smoke test)
	bash scripts/up.sh

deploy:  ## re-deploy code to the running machines
	bash scripts/deploy.sh

demo:    ## smoke test + show the same request on all three machines
	bash scripts/demo.sh

loadtest: ## latency per cache state + warm throughput (system must be up)
	bash loadtest/run.sh

monitor: ## open Grafana on http://localhost:3000 through an SSH tunnel
	bash scripts/tunnel.sh

status:  ## are the machines running?
	bash scripts/aws-power.sh status

stop:    ## pause (cheap), keeps the machines
	bash scripts/aws-power.sh stop

start:   ## resume paused machines (public IPs change)
	bash scripts/aws-power.sh start

down:    ## destroy ALL cloud resources and verify nothing is left
	bash scripts/down.sh
