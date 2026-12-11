#!/bin/sh
# One-time setup in the stack directory: generates .env with random secrets
# (never printed) and renders config/prod.yaml from prod.yaml.tmpl.
# Re-running keeps an existing .env.
set -eu
cd "$(dirname "$0")"
umask 077

if [ ! -f .env ]; then
	{
		echo "SITE_ADDRESS=:80"
		for name in POSTGRES_PASSWORD MONGO_PASSWORD MINIO_PASSWORD JWT_SECRET CALLBACK_API_KEY MODSNOW_TOKEN ASUTP_TOKEN; do
			echo "$name=$(openssl rand -hex 24)"
		done
		# The backend refuses an empty key; replace with a real OpenWeather key to enable weather.
		echo "WEATHER_API_KEY=disabled"
	} > .env
	echo ".env created"
fi

mkdir -p config
set -a
. ./.env
set +a
envsubst < prod.yaml.tmpl > config/prod.yaml
# The backend container runs as uid 1000, the owner of the stack directory.
chmod 600 config/prod.yaml
chmod 700 config
echo "config/prod.yaml rendered"
