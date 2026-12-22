class Qmc < Formula
  desc "量子密信命令行工具：定时签到 + Telegram 通知"
  homepage "https://github.com/yv927mt6t6-code/qmc-cli"
  version "1.1.0"
  license "MIT"

  # 按平台和架构选产物：六个平台的二进制在 Release 里各有一个 tar.gz。
  # Homebrew 的 OS 模块只有 mac?/linux?，Windows 用 RUBY_PLATFORM 判断。
  windows = RUBY_PLATFORM.include?("mswin") || RUBY_PLATFORM.include?("mingw")

  if OS.mac?
    if Hardware::CPU.arm?
      url "https://github.com/yv927mt6t6-code/qmc-cli/releases/download/v#{version}/qmc-darwin-arm64.tar.gz"
      sha256 "fab785c991ec5bfd04cf14fbdfc47b52a8354fd4ccd259c4c17cc752fe15ec8f"
    else
      url "https://github.com/yv927mt6t6-code/qmc-cli/releases/download/v#{version}/qmc-darwin-amd64.tar.gz"
      sha256 "376dafa1f4f9188abe886c458930fdd2114a2797f2e54b11b8c69022a99fcd96"
    end
  elsif OS.linux?
    if Hardware::CPU.arm?
      url "https://github.com/yv927mt6t6-code/qmc-cli/releases/download/v#{version}/qmc-linux-arm64.tar.gz"
      sha256 "3880ef0ca0176e91ebe6407f4d0969e10c57bb9fe905fe45e523efcfdcf7b08d"
    else
      url "https://github.com/yv927mt6t6-code/qmc-cli/releases/download/v#{version}/qmc-linux-amd64.tar.gz"
      sha256 "38d97df639010907f49e18ebf78dd8e4f7f8673c71305b3bd22d11e04d6b595a"
    end
  elsif windows
    if Hardware::CPU.arm?
      url "https://github.com/yv927mt6t6-code/qmc-cli/releases/download/v#{version}/qmc-windows-arm64.exe.tar.gz"
      sha256 "2f2471ce713afc852e0b20ea5f3a6851e215c27d415b1fafa1360e748e5bf8d2"
    else
      url "https://github.com/yv927mt6t6-code/qmc-cli/releases/download/v#{version}/qmc-windows-amd64.exe.tar.gz"
      sha256 "a0ecaa851a762b312ed653b575dab884c518f0fc6049b108867c2a5b7ee2feee"
    end
  end

  def install
    if RUBY_PLATFORM.include?("mswin") || RUBY_PLATFORM.include?("mingw")
      bin.install "qmc.exe"
    else
      bin.install "qmc"
    end
  end

  def caveats
    <<~EOS
      Homebrew 7 起，第三方 tap 要先信任才能安装。如果上面报
      「untrusted tap」，先跑一次：

        brew trust yv927mt6t6-code/qmc

      qmc 需要一个 .env 配置文件（手机号、密码、考勤点名称）。
      它不在 Homebrew 的安装目录里 —— 请自己建一个运行目录，
      把 .env 和 qmc 放在同一个目录，程序的定时任务会指向那里：

        mkdir -p ~/.config/qmc
        curl -sLO https://raw.githubusercontent.com/yv927mt6t6-code/qmc-cli/main/.env.example
        mv .env.example ~/.config/qmc/.env
        chmod 600 ~/.config/qmc/.env
        $EDITOR ~/.config/qmc/.env

      然后把二进制也放进那个目录，再装定时任务：

        ln -sf $(which qmc) ~/.config/qmc/qmc
        cd ~/.config/qmc && qmc schedule install

      详细说明见 https://github.com/yv927mt6t6-code/qmc-cli#下载与安装
    EOS
  end
end
