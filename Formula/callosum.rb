class Callosum < Formula
  desc "Local-first runtime for coding agents and persistent assistants"
  homepage "https://github.com/cheetahbyte/project-callosum"
  version "0.3.1"
  license all_of: ["AGPL-3.0-only", "Apache-2.0"]

  head do
    url "https://github.com/cheetahbyte/project-callosum.git", branch: "main"

    depends_on "bun" => :build
    depends_on "go" => :build
  end

  on_macos do
    on_arm do
      url "https://github.com/cheetahbyte/project-callosum/releases/download/v0.3.1/callosum-0.3.1-darwin-arm64.tar.gz"
      sha256 "2ddc0dda7020d6bd96c704217ee233e2e51353ced75bec49a71058b4d1ae2bb3"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/cheetahbyte/project-callosum/releases/download/v0.3.1/callosum-0.3.1-linux-arm64.tar.gz"
      sha256 "3b6191dbc1f67b81a7fcda96aa682d8663c0d005fef41e85498704621e2ee5f3"
    end
    on_intel do
      url "https://github.com/cheetahbyte/project-callosum/releases/download/v0.3.1/callosum-0.3.1-linux-amd64.tar.gz"
      sha256 "400ef6e298302d189fdc15d4b93b93011e2365822c2dc95d99baf872310cc475"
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
