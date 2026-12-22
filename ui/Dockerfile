# Build the bundle, then ship it in a shell-capable image: the ArgoPlane chart
# runs a `cp` init container from this image to put the bundle into
# argocd-server.
FROM node:24-alpine@sha256:deb5d6677935319519001805859a80efb24b45a7e9e291f574809f3b938eba6f AS build
WORKDIR /app
COPY package.json package-lock.json ./
COPY shared ./shared
RUN npm ci --ignore-scripts
COPY tsconfig.json webpack.config.js ./
COPY src ./src
RUN npm run build

FROM busybox:1.38@sha256:850f8d5ddea5167d5818f023fbbf809d9dcffc9d3c844e597e26b27b401ab7d5
COPY --from=build /app/dist/extension-proxmox.js /extensions/
USER 65534:65534
