BIN := brala

.PHONY: build
build:
	go build -o $(BIN) .

.PHONY: test
test:
	go test -race ./...

.PHONY: coverage
coverage:
	go test -coverprofile=coverage.out ./...
	go tool cover -func=coverage.out
	go tool cover -html=coverage.out -o coverage.html
