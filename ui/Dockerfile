# Build the bundle, then ship it in a shell-capable image: the ArgoPlane chart
# runs a `cp` init container from this image to put the bundle into
# argocd-server.
FROM node:26-alpine@sha256:5f34ae846dc28d3666d2929d94301a3cf79ca946c36f467525ee869dfb171e33 AS build
WORKDIR /app
COPY package.json package-lock.json ./
RUN npm ci --ignore-scripts
COPY tsconfig.json webpack.config.js ./
COPY src ./src
RUN npm run build

FROM busybox:1.38@sha256:850f8d5ddea5167d5818f023fbbf809d9dcffc9d3c844e597e26b27b401ab7d5
COPY --from=build /app/dist/extension-proxmox.js /extensions/
USER 65534:65534
