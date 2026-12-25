.PHONY: run test test-integration build migrate

run:
	$(MAKE) -C backend run

test:
	$(MAKE) -C backend test

test-integration:
	$(MAKE) -C backend test-integration

build:
	$(MAKE) -C backend build

migrate:
	$(MAKE) -C backend migrate
