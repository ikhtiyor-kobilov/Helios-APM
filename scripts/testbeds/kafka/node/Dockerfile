FROM node:22-alpine
WORKDIR /app
RUN npm init -y >/dev/null \
 && npm install kafkajs @opentelemetry/api @opentelemetry/auto-instrumentations-node
COPY producer.js consumer.js ./
