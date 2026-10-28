FROM node:22-alpine
WORKDIR /app
COPY package.json server.js ./
RUN npm install --omit=dev @opentelemetry/auto-instrumentations-node
EXPOSE 8300
CMD ["node", "server.js"]
