### Fixed
- A request that a reverse proxy refuses with a 413 and no error code, such as an upload over its body limit, now names the proxy setting to raise. It used to show `HTTP 413`.
