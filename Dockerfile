# The container a node runs restic and the saved-volume scripts in
# (README.md).
#
# restic 0.20.0, by the digest of its multi-arch index: linux/amd64 and
# linux/arm64 are in it.
FROM restic/restic:0.20.0@sha256:93999df80d4ac6cb148e82d2ef1fe6a81996f17ff535e772723538211b31555a

# The scripts the agent runs next to restic. Their mode in the repository is
# 0755, and COPY keeps it.
COPY scripts/ /ksv/
