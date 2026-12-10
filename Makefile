.PHONY: test lint demo

test:
	test -z "$$(gofmt -l plugin tests)"
	go vet ./...
	go test -race ./...

lint:
	claude plugin validate ./plugin --strict
	claude plugin validate . --strict

# Exit 1 means it found problems, which broken.yaml has on purpose.
demo:
	go run ./plugin/scripts examples/shop/broken.yaml || test $$? -eq 1
	go run ./plugin/scripts examples/shop/fixed.yaml
	go run ./plugin/scripts tests/testdata/real/airflow.yaml || test $$? -eq 1
