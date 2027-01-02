class Axon < Formula
  desc "TUI for the Callosum coding agent runtime"
  homepage "https://github.com/cheetahbyte/project-callosum"
  version "@VERSION@"
  license "AGPL-3.0-only"

  head do
    url "https://github.com/cheetahbyte/project-callosum.git", branch: "main"

    depends_on "go" => :build
  end

  depends_on "cheetahbyte/callosum/callosum"

  on_macos do
    on_arm do
      url "@BASE@/axon-@VERSION@-darwin-arm64.tar.gz"
      sha256 "@SHA256:axon-darwin-arm64@"
    end
  end

  on_linux do
    on_arm do
      url "@BASE@/axon-@VERSION@-linux-arm64.tar.gz"
      sha256 "@SHA256:axon-linux-arm64@"
    end
    on_intel do
      url "@BASE@/axon-@VERSION@-linux-amd64.tar.gz"
      sha256 "@SHA256:axon-linux-amd64@"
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
