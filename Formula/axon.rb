class Axon < Formula
  desc "TUI for the Callosum coding agent runtime"
  homepage "https://github.com/cheetahbyte/project-callosum"
  version "0.3.0"
  license "AGPL-3.0-only"

  head do
    url "https://github.com/cheetahbyte/project-callosum.git", branch: "main"

    depends_on "go" => :build
  end

  depends_on "cheetahbyte/callosum/callosum"

  on_macos do
    on_arm do
      url "https://github.com/cheetahbyte/project-callosum/releases/download/v0.3.0/axon-0.3.0-darwin-arm64.tar.gz"
      sha256 "dfacf48f4bfdc8c9838553a50b9d9b638be25a9f7407cab049309eddfed732fc"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/cheetahbyte/project-callosum/releases/download/v0.3.0/axon-0.3.0-linux-arm64.tar.gz"
      sha256 "fc2e617625847163d0c6409c10776ed6df54f31a2255b22065dadce418b3d0cd"
    end
    on_intel do
      url "https://github.com/cheetahbyte/project-callosum/releases/download/v0.3.0/axon-0.3.0-linux-amd64.tar.gz"
      sha256 "a67f8b2922825163d9de6541b0d45232c798eb8c73a799e43f92fdfa480764f2"
    end
  end

  def install
    if build.head?
      cd "apps/axon" do
        system "go", "build", *std_go_args, "./cmd/axon"
      end
    else
      bin.install "axon"
    end
  end

  test do
    assert_match(/^axon @ /, shell_output("#{bin}/axon version"))
    assert_match "Usage: callosum", shell_output("#{formula_opt_bin("callosum")}/callosum --help")
  end
end
