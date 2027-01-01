package comparison

import (
	"context"
	"io"
	"runtime"
	"time"

	"github.com/fewerparts/distroless/internal/engine"
	"github.com/fewerparts/distroless/internal/tool"
)

const repository = "gcr.io/distroless/static-debian13"
const index = "sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5"

var manifests = map[string]string{
	"amd64": "sha256:89e00a7e78df216bcbf495e7f43135f03ddbd3e98024a4104731872d6c8cf3c6",
	"arm64": "sha256:1bc76f0b74a48a40fc9856f2d412d6dded9c796c5bd36d7a3f4381f24b5f6bd3",
}

func crane(arch string) tool.Artifact {
	return tool.Artifact{
		Release:  "google/go-containerregistry/releases/download/v0.22.1",
		Filename: "go-containerregistry_Linux_" + map[string]string{"amd64": "x86_64", "arm64": "arm64"}[arch] + ".tar.gz",
		SHA256: map[string]string{
			"amd64": "0ab7a1d6932a213aed964ce97666c3077fe691c8606413674a8b3e0b9ec4cda0",
			"arm64": "898c0cff975f898a33e8c4580bdafb0e7c02c7faa33374e946762f97c4ab7110",
		}[arch],
	}
}

func pull(ctx context.Context, log io.Writer) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	docker, err := engine.Open(ctx)
	if err != nil {
		return nil, err
	}
	defer docker.Close()
	worker, err := tool.Worker(ctx, docker, map[string]tool.Artifact{"crane": crane(runtime.GOARCH)}, false, log)
	if err != nil {
		return nil, err
	}
	defer docker.Remove("image", "rm", worker)
	id, err := docker.Text(ctx, nil, "create", "--pull=never", "--user=65532:65532", "--cap-drop=ALL",
		"--security-opt=no-new-privileges", "-e", "HOME=/work", "-e", "TMPDIR=/work", "--workdir=/work", worker,
		"/crane", "pull", "--format=oci", "--platform=linux/"+runtime.GOARCH, repository+"@"+index, "/work/image")
	if err != nil {
		return nil, err
	}
	defer docker.Remove("rm", "-f", id)
	if _, err := docker.Run(ctx, nil, "start", "--attach", id); err != nil {
		return nil, err
	}
	return docker.Run(ctx, nil, "cp", id+":/work/image/.", "-")
}
