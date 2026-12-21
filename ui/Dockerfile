# Build the bundle, then ship it in a shell-capable image: the ArgoPlane chart
# runs a `cp` init container from this image to put the bundle into
# argocd-server.
FROM node:25-alpine@sha256:bdf2cca6fe3dabd014ea60163eca3f0f7015fbd5c7ee1b0e9ccb4ced6eb02ef4 AS build
WORKDIR /app
COPY package.json package-lock.json ./
COPY shared ./shared
RUN npm ci
COPY tsconfig.json webpack.config.js ./
COPY src ./src
RUN npm run build

FROM busybox:1.38@sha256:850f8d5ddea5167d5818f023fbbf809d9dcffc9d3c844e597e26b27b401ab7d5
COPY --from=build /app/dist/extension-proxmox.js /extensions/
