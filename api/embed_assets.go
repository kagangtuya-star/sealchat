package api

import (
	_ "embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v2"

	"sealchat/model"
	"sealchat/service"
)

//go:embed embed/channel-app-sdk.mjs
var channelAppSDKModule []byte

// Public Channel App asset routes. They expose only the frontend index of a
// validated package: never manifest.json, backend code, archives or secrets.
const (
	embedAssetRoutePrefix   = "/api/v1/embed-assets/"
	embedRuntimeRoutePrefix = "/api/v1/embed-runtime/"
	embedLibraryRoutePrefix = "/api/v1/embed-libs/"
	channelAppSDKRoute      = "/api/v1/channel-app-sdk.mjs"
)

var embedLibraryFS fs.FS

func bindEmbedAssetPublicRoutes(v1 fiber.Router, uiStatic fs.FS) {
	embedLibraryFS = uiStatic
	v1.Get("/embed-assets/:publicHash/frontend/*", EmbedAssetHandler)
	v1.Head("/embed-assets/:publicHash/frontend/*", EmbedAssetHandler)
	v1.Get("/embed-runtime/:publicHash/frontend/*", EmbedRuntimeHandler)
	v1.Head("/embed-runtime/:publicHash/frontend/*", EmbedRuntimeHandler)
	v1.Get("/embed-runtime/:publicHash/:packageHash/frontend/*", EmbedRuntimeHandler)
	v1.Head("/embed-runtime/:publicHash/:packageHash/frontend/*", EmbedRuntimeHandler)
	v1.Get("/embed-libs/three/:version/*", EmbedLibraryHandler)
	v1.Get("/channel-app-sdk.mjs", ChannelAppSDKHandler)
}

// setPublicEmbedHeaders replaces the global credentialed CORS reflection:
// anonymous opaque-origin documents and workers may read, cookies never apply.
func setPublicEmbedHeaders(c *fiber.Ctx) {
	c.Set(fiber.HeaderAccessControlAllowOrigin, "*")
	c.Response().Header.Del(fiber.HeaderAccessControlAllowCredentials)
	c.Set("Cross-Origin-Resource-Policy", "cross-origin")
	c.Set("X-Content-Type-Options", "nosniff")
	c.Set("Referrer-Policy", "no-referrer")
}

func embedRequestPath(c *fiber.Ctx) (string, string, bool) {
	publicHash := strings.ToLower(strings.TrimSpace(c.Params("publicHash")))
	if !model.ValidEmbedPackageHash(publicHash) {
		return "", "", false
	}
	relative := c.Params("*")
	if relative == "" || strings.Contains(relative, "\\") || strings.Contains(relative, "\x00") || path.Clean(relative) != relative ||
		strings.HasPrefix(relative, "/") || strings.HasPrefix(relative, "../") || relative == ".." {
		return "", "", false
	}
	return publicHash, relative, true
}

func embedNotFound(c *fiber.Ctx) error {
	setPublicEmbedHeaders(c)
	c.Set(fiber.HeaderCacheControl, "no-store")
	return c.Status(fiber.StatusNotFound).SendString("not found")
}

func isActiveEmbedDocument(mime string) bool {
	media := strings.ToLower(strings.TrimSpace(strings.SplitN(mime, ";", 2)[0]))
	return media == "text/html" || media == "image/svg+xml"
}

// EmbedAssetHandler serves one immutable, content-addressed public file.
func EmbedAssetHandler(c *fiber.Ctx) error {
	publicHash, relative, ok := embedRequestPath(c)
	if !ok {
		return embedNotFound(c)
	}
	return serveEmbedPublicFile(c, publicHash, relative)
}

func serveEmbedPublicFile(c *fiber.Ctx, publicHash, relative string) error {
	reader, file, err := service.OpenEmbedPublicFile(c.UserContext(), publicHash, relative)
	if err != nil {
		if errors.Is(err, service.ErrEmbedAssetNotFound) {
			return embedNotFound(c)
		}
		setPublicEmbedHeaders(c)
		c.Set(fiber.HeaderCacheControl, "no-store")
		return c.Status(fiber.StatusServiceUnavailable).SendString("asset unavailable")
	}
	defer reader.Close()
	setPublicEmbedHeaders(c)
	etag := `"` + file.SHA256 + `"`
	c.Set(fiber.HeaderContentType, file.MIME)
	c.Set(fiber.HeaderCacheControl, service.EmbedAssetCacheControl)
	c.Set(fiber.HeaderETag, etag)
	c.Set(fiber.HeaderAcceptRanges, "bytes")
	if isActiveEmbedDocument(file.MIME) {
		// Opened directly, HTML/SVG still cannot run with SealChat's origin.
		c.Set(fiber.HeaderContentSecurityPolicy, service.EmbedRuntimeSandboxCSP)
	}
	if match := c.Get(fiber.HeaderIfNoneMatch); match != "" && (match == etag || match == "*" || strings.Contains(match, etag)) {
		return c.SendStatus(fiber.StatusNotModified)
	}
	if c.Method() == fiber.MethodHead {
		c.Set(fiber.HeaderContentLength, strconv.FormatInt(file.Size, 10))
		return c.SendStatus(fiber.StatusOK)
	}
	if rangeHeader := strings.TrimSpace(c.Get(fiber.HeaderRange)); rangeHeader != "" {
		if seeker, ok := reader.(io.ReadSeeker); ok {
			start, end, valid := parseSingleByteRange(rangeHeader, file.Size)
			if !valid {
				c.Set(fiber.HeaderContentRange, fmt.Sprintf("bytes */%d", file.Size))
				return c.SendStatus(fiber.StatusRequestedRangeNotSatisfiable)
			}
			if _, err := seeker.Seek(start, io.SeekStart); err != nil {
				return c.SendStatus(fiber.StatusInternalServerError)
			}
			data, err := io.ReadAll(io.LimitReader(seeker, end-start+1))
			if err != nil {
				return c.SendStatus(fiber.StatusInternalServerError)
			}
			c.Set(fiber.HeaderContentRange, fmt.Sprintf("bytes %d-%d/%d", start, end, file.Size))
			return c.Status(fiber.StatusPartialContent).Send(data)
		}
	}
	data, err := io.ReadAll(io.LimitReader(reader, file.Size+1))
	if err != nil || int64(len(data)) != file.Size {
		c.Set(fiber.HeaderCacheControl, "no-store")
		return c.Status(fiber.StatusServiceUnavailable).SendString("asset unavailable")
	}
	return c.Send(data)
}

// parseSingleByteRange accepts "bytes=a-b", "bytes=a-" and "bytes=-n".
func parseSingleByteRange(header string, size int64) (int64, int64, bool) {
	if !strings.HasPrefix(header, "bytes=") || strings.Contains(header, ",") || size <= 0 {
		return 0, 0, false
	}
	spec := strings.TrimPrefix(header, "bytes=")
	parts := strings.SplitN(spec, "-", 2)
	if len(parts) != 2 {
		return 0, 0, false
	}
	if parts[0] == "" {
		suffix, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil || suffix <= 0 {
			return 0, 0, false
		}
		if suffix > size {
			suffix = size
		}
		return size - suffix, size - 1, true
	}
	start, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || start < 0 || start >= size {
		return 0, 0, false
	}
	end := size - 1
	if parts[1] != "" {
		end, err = strconv.ParseInt(parts[1], 10, 64)
		if err != nil || end < start {
			return 0, 0, false
		}
		if end >= size {
			end = size - 1
		}
	}
	return start, end, true
}

// EmbedRuntimeHandler serves the managed document. HTML gets SealChat
// bootstrap and a sandbox CSP; other files behave like the asset gateway so
// unrewritten relative imports still resolve within the same tree.
func EmbedRuntimeHandler(c *fiber.Ctx) error {
	publicHash, relative, ok := embedRequestPath(c)
	if !ok {
		return embedNotFound(c)
	}
	if !strings.HasPrefix(service.EmbedAssetMIMEType(relative), "text/html") {
		return serveEmbedPublicFile(c, publicHash, relative)
	}
	requestPath := c.Path()
	runtimePath := embedRuntimeRoutePrefix + publicHash
	packageHash := c.Params("packageHash")
	if packageHash != "" {
		if !model.ValidEmbedPackageHash(packageHash) {
			return embedNotFound(c)
		}
		runtimePath += "/" + packageHash
	}
	marker := runtimePath + "/frontend/"
	index := strings.LastIndex(requestPath, marker)
	if index < 0 {
		return embedNotFound(c)
	}
	webPrefix := requestPath[:index]
	options := service.EmbedRuntimeOptions{
		RuntimeBase: webPrefix + marker,
		PackageHash: packageHash,
		GatewayBase: webPrefix + embedAssetRoutePrefix + publicHash + "/frontend/",
		LibraryBase: webPrefix + embedLibraryRoutePrefix,
		SDKURL:      webPrefix + channelAppSDKRoute,
	}
	document, err := service.BuildEmbedRuntimeHTML(c.UserContext(), publicHash, relative, options)
	if err != nil {
		if errors.Is(err, service.ErrEmbedAssetNotFound) {
			return embedNotFound(c)
		}
		setPublicEmbedHeaders(c)
		c.Set(fiber.HeaderCacheControl, "no-store")
		return c.Status(fiber.StatusServiceUnavailable).SendString("runtime unavailable")
	}
	setPublicEmbedHeaders(c)
	c.Set(fiber.HeaderContentType, "text/html; charset=utf-8")
	c.Set(fiber.HeaderCacheControl, "no-store")
	c.Set(fiber.HeaderContentSecurityPolicy, service.EmbedRuntimeSandboxCSP)
	if c.Method() == fiber.MethodHead {
		return c.SendStatus(fiber.StatusOK)
	}
	return c.Send(document)
}

// EmbedLibraryHandler serves platform-pinned libraries bundled into ui/dist.
// Only the exact pinned version is available.
func EmbedLibraryHandler(c *fiber.Ctx) error {
	version := c.Params("version")
	relative := c.Params("*")
	if version != service.ChannelAppThreeVersion || embedLibraryFS == nil || relative == "" || path.Clean(relative) != relative ||
		strings.HasPrefix(relative, "/") || strings.HasPrefix(relative, "../") || strings.Contains(relative, "\\") {
		return embedNotFound(c)
	}
	mime := service.EmbedAssetMIMEType(relative)
	if mime == "" || isActiveEmbedDocument(mime) {
		return embedNotFound(c)
	}
	data, err := fs.ReadFile(embedLibraryFS, "ui/dist/channel-app-libs/three/"+version+"/"+relative)
	if err != nil {
		return embedNotFound(c)
	}
	setPublicEmbedHeaders(c)
	c.Set(fiber.HeaderContentType, mime)
	c.Set(fiber.HeaderCacheControl, service.EmbedAssetCacheControl)
	return c.Send(data)
}

// ChannelAppSDKHandler serves the generated ESM SDK for managed app documents.
func ChannelAppSDKHandler(c *fiber.Ctx) error {
	setPublicEmbedHeaders(c)
	c.Set(fiber.HeaderContentType, "text/javascript; charset=utf-8")
	c.Set(fiber.HeaderCacheControl, "public, max-age=300")
	return c.Send(channelAppSDKModule)
}
