class Callosum < Formula
  desc "Local-first runtime for coding agents and persistent assistants"
  homepage "https://github.com/cheetahbyte/project-callosum"
  version "0.3.0"
  license all_of: ["AGPL-3.0-only", "Apache-2.0"]

  head do
    url "https://github.com/cheetahbyte/project-callosum.git", branch: "main"

    depends_on "bun" => :build
    depends_on "go" => :build
  end

  on_macos do
    on_arm do
      url "https://github.com/cheetahbyte/project-callosum/releases/download/v0.3.0/callosum-0.3.0-darwin-arm64.tar.gz"
      sha256 "8abf5e38fda697c1b06de4bc1324757017e58a7963671a2b326e1f8f878e063d"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/cheetahbyte/project-callosum/releases/download/v0.3.0/callosum-0.3.0-linux-arm64.tar.gz"
      sha256 "636931ffa16c079478bcd9f33a783206701a3c8147732f0feb7a5432f6200e03"
    end
    on_intel do
      url "https://github.com/cheetahbyte/project-callosum/releases/download/v0.3.0/callosum-0.3.0-linux-amd64.tar.gz"
      sha256 "b22b34dd7ebc51ae260139349275d899a017b5d2e5d10c7c43fc35b02649c79d"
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
