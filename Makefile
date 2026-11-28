APP=$(shell basename $(shell git remote get-url origin) .git)
REGISTRY=ogoncharenko32
VERSION=$(shell git describe --tags --abbrev=0)-$(shell git rev-parse --short HEAD)
TARGETOS=linux #darwin windows 
TARGETARCH=arm64 #amd64

SHELL := /bin/bash
.PHONY: run

format:
	gofmt -s -w ./

lint:
	golint

test:
	go test -v

get:
	go get

build: format get
	CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -v -o kbot -ldflags "-X="github.com/ogoncharenko32/kbot/cmd.appVersion=${VERSION}

image:
	docker build -t ${REGISTRY}/${APP}:${VERSION}-${TARGETARCH} .

push:
	docker push ${REGISTRY}/${APP}:${VERSION}-${TARGETARCH}

run:
		@read -s -p "Введіть TELE_TOKEN: " TELE_TOKEN; \
		echo; \
		[ -n "$$TELE_TOKEN" ] || { echo "Токен не вказано"; exit 1; }; \
		read -r -p "Введіть TELE_CHAT_ID (необов'язково): " TELE_CHAT_ID; \
		read -r -p "POWER_PROBE_TARGET [192.168.1.189]: " POWER_PROBE_TARGET; \
		POWER_PROBE_TARGET=$${POWER_PROBE_TARGET:-192.168.1.189}; \
		docker run --rm \
		-e TELE_TOKEN="$$TELE_TOKEN" \
		-e TELE_CHAT_ID="$$TELE_CHAT_ID" \
		-e POWER_PROBE_TARGET="$$POWER_PROBE_TARGET" \
		-d ${REGISTRY}/${APP}:${VERSION}-${TARGETARCH}

clean:
	rm -rf kbot && docker rmi -f ${REGISTRY}/${APP}:${VERSION}-${TARGETARCH}