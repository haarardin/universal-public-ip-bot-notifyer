.PHONY: build up down status logs routes vpn-stop vpn-start

build:
	bash deploy/control.sh build

up:
	bash deploy/control.sh up

down:
	bash deploy/control.sh down

status:
	bash deploy/control.sh status

logs:
	bash deploy/control.sh logs

routes:
	bash deploy/control.sh routes

vpn-stop:
	bash deploy/control.sh vpn-stop

vpn-start:
	bash deploy/control.sh vpn-start
