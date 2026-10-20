FROM node:22-alpine
WORKDIR /app
COPY package.json .
RUN npm install --omit=dev \
 && npm install @opentelemetry/api @opentelemetry/auto-instrumentations-node
COPY server.js .
CMD ["node", "server.js"]
