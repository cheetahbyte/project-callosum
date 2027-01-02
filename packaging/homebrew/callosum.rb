class Callosum < Formula
  desc "Local-first runtime for coding agents and persistent assistants"
  homepage "https://github.com/cheetahbyte/project-callosum"
  version "@VERSION@"
  license all_of: ["AGPL-3.0-only", "Apache-2.0"]

  head do
    url "https://github.com/cheetahbyte/project-callosum.git", branch: "main"

    depends_on "bun" => :build
    depends_on "go" => :build
  end

  on_macos do
    on_arm do
      url "@BASE@/callosum-@VERSION@-darwin-arm64.tar.gz"
      sha256 "@SHA256:callosum-darwin-arm64@"
    end
  end

  on_linux do
    on_arm do
      url "@BASE@/callosum-@VERSION@-linux-arm64.tar.gz"
      sha256 "@SHA256:callosum-linux-arm64@"
    end
    on_intel do
      url "@BASE@/callosum-@VERSION@-linux-amd64.tar.gz"
      sha256 "@SHA256:callosum-linux-amd64@"
    end
  end

  def install
    if build.head?
      system "go", "build", *std_go_args, "./cmd/callosum"
      cd "apps/web" do
        system "bun", "install", "--frozen-lockfile"
        system "bun", "--bun", "vite", "build", "--mode", "live", "--outDir", pkgshare/"web", "--emptyOutDir"
      end
    else
      bin.install "callosum"
      pkgshare.install "web"
    end
  end

  test do
    assert_match "Usage: callosum", shell_output("#{bin}/callosum --help")
    assert_path_exists pkgshare/"web/index.html"
  end
end
