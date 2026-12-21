# Build the bundle, then ship it in a shell-capable image: the ArgoPlane chart
# runs a `cp` init container from this image to put the bundle into
# argocd-server.
FROM node:24-alpine AS build
WORKDIR /app
COPY package.json package-lock.json ./
COPY shared ./shared
RUN npm ci
COPY tsconfig.json webpack.config.js ./
COPY src ./src
RUN npm run build

FROM busybox:1.38
COPY --from=build /app/dist/extension-proxmox.js /extensions/
